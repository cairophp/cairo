// Package core is Cairo's core engine: it embeds a thread-safe (ZTS) PHP
// into the Go process and moves work between Go and PHP threads.
//
// The model, in one paragraph: a request runs in a PHP fiber on one PHP
// thread, and fibers it starts with Cairo\async() run next to it on the same
// thread. A fiber is PHP's alone: its context, its deadline and its waits
// for a sleep or a channel stay on the thread. When a fiber asks for an I/O
// operation, it suspends, and a goroutine performs the operation under the
// request's context.Context and then wakes the fiber. So one PHP thread can
// hold thousands of requests, and a goroutine exists only for as long as an
// operation runs. CPU-heavy work goes to a separate pool of PHP threads
// through Cairo\offload(), so it never stalls the fibers on a request thread.
//
// What Go has for a PHP thread and what a thread answers cross in queues
// that neither side calls the other for (loop.h, outbox.h): a PHP thread
// calls into Go only for an operation of one of its fibers.
//
// Everything else is an extension: a server, a client, a database driver, a
// hook, a diagnostic. An extension joins from its own package with the
// Register functions and the exported methods of Engine. The core imports
// none of them (boundary_test.go).
package core

/*
// -O2 is here and not in CGO_CFLAGS: the build scripts set that variable to
// PHP's include paths, which drops Go's default of -g -O2.
#cgo CFLAGS: -D_GNU_SOURCE -O2
#cgo LDFLAGS: -lphp
#include <stdlib.h>
#include "cairo.h"
#include "mainthread.h"
*/
import "C"

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/cairophp/cairo/internal/spec"
)

// inboxSize bounds how many events can queue for one PHP thread before a
// call for it waits, and the first that waits looks again every inboxRetry
// (acquire). It does not limit requests in flight. What Go has for a fiber
// that already runs (the result of an operation, the end of its context) is
// queued regardless: a fiber waits for one result at most.
const (
	inboxSize  = 4096
	inboxRetry = time.Millisecond
)

// Engine is the embedded PHP runtime. There is one per process: PHP's
// process-wide state cannot be initialised twice.
type Engine struct {
	serverFile  string
	runtimeFile string
	log         *slog.Logger
	phpIni      string
	noINI       bool           // Options.NoINI
	ini         string         // Options.INI
	config      map[string]any // Options.Config
	cli         bool           // PHP's command line runs (RunCLI): no server file, one thread
	entry       string         // Options.Entry
	entryArgs   map[string]any // Options.EntryArgs
	// RunCLI: the call that the script is (0: it runs outside the
	// scheduler), and what ends its context.
	script    int64
	scriptEnd context.CancelFunc

	table   [maxThreads]atomic.Pointer[thread] // live PHP threads by thread id
	workers []atomic.Pointer[thread]           // run requests as fibers; a slot's thread is replaced on recycle
	offload []atomic.Pointer[thread]           // run Cairo\offload() jobs, one at a time each
	// lateOffload: nobody named a number of offload threads, so each runs
	// server.php when its first job comes, not at its start: an app that
	// never calls offload() boots on its request threads alone.
	lateOffload bool

	drainMu  sync.Mutex
	draining int // request threads replaced at a limit that have not ended (drain.go)
	tidMu    sync.Mutex
	freeTids []int // thread ids of recycled threads, for reuse
	nextTid  int

	spec     *spec.Spec
	rawSpec  []byte
	validate func(*spec.Spec) error // Options.Validate

	// slots caps requests in flight (App::maxInFlight() per request thread);
	// nil when there is no cap.
	slots *gate
	// policy is which waiting request goes next, and for how long one waits
	// (overload.go).
	policy queuePolicy
	// isolated: a request thread runs one request at a time (isolated.go).
	isolated bool

	// newProbe makes the probe of each request (ProbeRequests); nil when no
	// extension asked for one.
	newProbe func() Probe

	nextID atomic.Int64 // ids of calls and operations
	counts counters     // what Stats reports of the threads' lives

	outbox *os.File // what collect waits on; closed once the PHP threads have ended
	// One goroutine at a time hands on what the threads queued: the
	// collecting one, or a call's that looks for its own answer (look.go).
	delivering sync.Mutex
	looks      looks
	queue      *uintptr // where the outbox's queue begins, in C's memory

	main    *mainRun // the server file runs as a program (mainthread.go)
	program bool     // Options.Program
	args    []string // Options.Args
	threads int      // Options.Threads

	bootDone   chan error
	lifeMu     sync.Mutex // orders thread starts against Shutdown
	shutdownCh chan struct{}
	stopped    chan struct{}
	threadsWG  sync.WaitGroup
	threadErrs chan error

	reloadMu sync.Mutex   // one Reload at a time
	reloads  atomic.Int64 // how many began: a thread that starts after the first reads its files anew

	// Every thread of the start had read the code: a thread that builds
	// another declaration after that read a server.php changed since.
	started atomic.Bool
}

type pool int

const (
	poolWorker pool = iota
	poolOffload
)

type thread struct {
	id       int
	pool     pool
	slot     int // index in its pool
	inflight atomic.Int64
	// The request it was given last in isolated mode: the one whose pool
	// slot it can still hold when it ends (threadExited).
	last atomic.Int64

	// What the thread's loop reads and writes without a call into Go: its
	// inbox, and since when it runs PHP.
	box *mailbox
	// The probe of the request that began the stretch of PHP the thread is
	// running; only the thread itself uses it (goTook, goWaitEnded, goRan).
	running Probe
	// The calls queued for this thread or taken by it and not answered
	// (requests), by id, and the contexts made for single
	// operations, by the operation's id (submit). The goroutine that queues
	// a call puts it in, the thread's PHP asks for what an operation runs
	// under (see own), and collect takes out what the thread answered.
	mu     sync.Mutex
	calls  map[int64]*call
	scoped map[int64]context.CancelFunc
	idle   []opWorker // goroutines that wait for an operation (opworker.go)
	ended  bool       // the thread ended: a goroutine that finishes an operation does not wait
	flying int        // operations of the thread that goroutines are running
	watch  watch      // the goroutine that looks out for the next one (opwatch.go)
	// Until the thread ends: what an operation runs under that does not end
	// with a request (life.go).
	life    context.Context
	endLife context.CancelFunc

	// Supervision (see supervise.go).
	sendMu   sync.RWMutex  // held for reading while an event is queued; taken to set retired and gone
	retired  bool          // no new requests may be queued here
	gone     bool          // the thread has ended and none takes its place: nothing may be queued here
	lost     atomic.Bool   // the same for a request thread that still has its pool slot: no call goes to it, and the process ends (lose)
	refused  atomic.Bool   // PHP did not let it start: opcache has a restart to do (startgate.h)
	retiring atomic.Bool   // a replacement was asked for; the thread exits once idle
	crashes  int           // crashes in a row without taking work in between
	kept     int           // replacements in a row that did not start (keep)
	bootMark int64         // calls served (mailbox) when the thread last started
	ready    chan struct{} // closed when the thread first came to its loop, or ended before
	up       bool          // ready is closed; collect's goroutine alone reads and sets it
	left     chan struct{} // closed when the thread ended after it asked for a replacement
	drains   bool          // replaced at a limit, it has one of the places of drain.go; under drainMu, as overdue
	overdue  string        // the limit it reached while all those places were taken, or ""

	// Reloads (see reload.go).
	swapped  chan struct{} // closed when its replacement has its pool slot
	place    atomic.Int32  // placed, placeSpare or placeNone (supervise.go)
	came     atomic.Bool   // it came to its loop
	differs  atomic.Bool   // it built another declaration than the boot thread
	outdated atomic.Bool   // it did so after the start: server.php changed on disk
	renewing atomic.Bool   // an offload thread that a reload told to end and start anew
	quiet    atomic.Bool   // replaced by a reload, which logs once for all its threads

	// What cairo_info() answered the thread, kept for its next PHP request
	// (a classic thread asks at each one); only the thread's own calls use it.
	info []byte
}

var (
	engineMu sync.Mutex
	engine   *Engine
)

// Options configures Start.
type Options struct {
	ServerFile string
	// Threads and OffloadThreads override server.php when > 0.
	Threads        int
	OffloadThreads int
	// PHPIni is a php.ini file or directory; empty searches PHP's usual
	// places, unless NoINI reads none at all.
	PHPIni string
	NoINI  bool
	// INI is php.ini lines that come after the file's (a cairo.yml's ini).
	INI string
	// Config is what the App of each thread starts from (a cairo.yml's
	// declaration), handed to PHP as it is: the core does not read it.
	Config map[string]any
	Logger *slog.Logger
	// Validate checks what the extensions declared: the engine reads only
	// the core's part. It runs in the declare phase, so its error fails
	// server.php there, as an error in the core's part does.
	Validate func(*spec.Spec) error
	// Entry is a PHP function (`Class::method`) that the declare phase calls
	// in place of running ServerFile, with the mode and EntryArgs: it
	// returns the App to declare, its own or the one ServerFile returns.
	// When that App's declaration says so (spec.Entry), the request threads
	// call it too, and it serves their requests. Empty runs ServerFile.
	Entry     string
	EntryArgs map[string]any
	// Program runs ServerFile as a program (`cairo run`), which need not
	// serve anything.
	Program bool
	// Args is the program's $argv: its file as it was named, then its
	// arguments.
	Args []string
}

// Start boots PHP, runs server.php once to collect its declaration (the
// declare phase), then starts the request threads and the offload threads.
func Start(opts Options) (_ *Engine, failed error) {
	engineMu.Lock()
	defer engineMu.Unlock()
	if engine != nil {
		return nil, errors.New("cairo: the PHP engine can only be started once per process")
	}
	serverFile, err := filepath.Abs(opts.ServerFile)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(serverFile); err != nil {
		return nil, fmt.Errorf("server file: %w", err)
	}
	runtimeFile, err := writeRuntime()
	if err != nil {
		return nil, err
	}
	defer func() {
		if failed != nil {
			// The boot thread removes the files when PHP shuts down, which
			// a start that failed never asks for.
			os.RemoveAll(filepath.Dir(runtimeFile))
		}
	}()
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	e := &Engine{
		serverFile:  serverFile,
		runtimeFile: runtimeFile,
		phpIni:      opts.PHPIni,
		noINI:       opts.NoINI,
		ini:         opts.INI,
		config:      opts.Config,
		log:         logger,
		validate:    opts.Validate,
		entry:       opts.Entry,
		entryArgs:   opts.EntryArgs,
		program:     opts.Program,
		args:        opts.Args,
		threads:     opts.Threads,
		bootDone:    make(chan error, 1),
		shutdownCh:  make(chan struct{}),
		stopped:     make(chan struct{}),
		threadErrs:  make(chan error, 1),
	}
	engine = e

	// The boot thread initialises PHP, runs the declare phase and, at the end,
	// shuts PHP down. PHP requires both on the same OS thread.
	go e.bootThread()
	if err := <-e.bootDone; err != nil {
		if ended := (*MainStatus)(nil); errors.As(err, &ended) {
			close(e.shutdownCh)
			<-e.stopped // its shutdown functions and destructors run, which can end it with another status
			if e.main != nil {
				ended.Status = int(e.main.status.Load())
			}
		}
		return nil, err
	}

	nw := pick(opts.Threads, e.spec.Threads)
	no := pick(opts.OffloadThreads, e.spec.OffloadThreads)
	e.lateOffload = opts.OffloadThreads <= 0 && e.spec.OffloadThreads <= 0
	if nw+no > maxThreads/2 {
		return nil, fmt.Errorf("too many PHP threads: %d (at most %d)", nw+no, maxThreads/2)
	}
	if os.Getenv("GOMAXPROCS") == "" {
		// A PHP thread calling into Go (for an operation of one of its fibers)
		// needs a free P. With only one P per CPU, net/http's goroutines hold
		// them all under load and PHP threads queue for one.
		runtime.GOMAXPROCS(runtime.GOMAXPROCS(0) + nw + no)
	}
	if os.Getenv("GOGC") == "" {
		// Go's live heap is small (request data lives in PHP), so with the
		// default of 100 it collects every few hundred requests. 400 measured
		// about 10% more requests per second for about 12 MiB more memory.
		debug.SetGCPercent(400)
	}
	e.policy = policyOf(e.spec)
	setIsolatedPolicy(e.policy)
	if e.spec.MaxInFlight > 0 {
		e.slots = newGate(e.spec.MaxInFlight*nw, e.policy)
	}
	e.isolated = e.spec.Isolated
	if !e.isolated {
		limitTotalMemory(e.spec)
	}
	isolatedSlots, running := 0, 0
	if e.isolated {
		isolatedSlots = nw
		if !e.spec.Classic { // PHP's own waits hold a classic thread: they would hold a place
			running = e.spec.MaxRunning
		}
	}
	if err := startIsolated(isolatedSlots, running); err != nil {
		return nil, err
	}
	e.workers = make([]atomic.Pointer[thread], nw)
	e.offload = make([]atomic.Pointer[thread], no)
	var all []*thread
	for i := 0; i < nw+no; i++ {
		if e.spec.Alone && i == 0 {
			e.workers[0].Store(e.main.thread)
			continue
		}
		tid, _ := e.allocTid()
		t := e.newThread(tid, poolWorker, i)
		if i >= nw {
			t.pool, t.slot = poolOffload, i-nw
			e.offload[t.slot].Store(t)
		} else {
			e.workers[t.slot].Store(t)
		}
		all = append(all, t)
	}
	setLook()
	if err := e.offloadPool(); err != nil {
		return nil, err
	}
	if e.outbox, err = openOutbox(); err != nil {
		return nil, err
	}
	e.queue = outboxQueue()
	go e.collect(e.outbox)
	for _, t := range all {
		e.threadsWG.Add(1)
		if err := e.startThread(t); err != nil {
			e.threadsWG.Done()
			return nil, err
		}
	}
	// Each thread reads server.php from disk: the servers listen, and --watch
	// takes its first look, once all have, so a change from then on is one
	// that a reload or a restart serves.
	for _, t := range all {
		<-t.ready
	}
	e.started.Store(true)
	e.log.Info("php threads started", "request_threads", nw, "offload_threads", no)
	for _, start := range startFuncs {
		if err := start(e); err != nil {
			return nil, err
		}
	}
	go sweepLeftRuntimes(e.log)
	return e, nil
}

// newThread makes the Go side of PHP thread tid and puts it in the table.
func (e *Engine) newThread(tid int, p pool, slot int) *thread {
	t := &thread{
		id: tid, pool: p, slot: slot, box: mailboxOf(tid),
		calls: map[int64]*call{}, scoped: map[int64]context.CancelFunc{},
		ready: make(chan struct{}), left: make(chan struct{}), swapped: make(chan struct{}),
	}
	// The mailbox is the thread id's: a thread that had the id before left
	// its count.
	t.bootMark = t.box.served.Load()
	t.beginLife()
	e.table[tid].Store(t)
	return t
}

// own returns the PHP thread that is calling into Go, from the id its C code
// passes: what a thread asks for is looked up in its own tables, so an id of
// another thread's is simply not found. nil outside a PHP thread of the
// pools (the declare phase).
func (e *Engine) own(tid C.int) *thread {
	if tid < 0 || tid >= maxThreads {
		return nil
	}
	return e.table[tid].Load()
}

func pick(override, declared int) int {
	if override > 0 {
		return override
	}
	if declared > 0 {
		return declared
	}
	return autoThreads
}

// autoThreads is what 'auto' means: the CPUs the process may use. Go's own
// default for GOMAXPROCS counts a container's CPU limit (cgroup quota),
// which runtime.NumCPU() does not: in a container limited to 2 CPUs of a
// 12-CPU host that was 12 threads, each with its booted app. Read before
// New() raises GOMAXPROCS, and only where no GOMAXPROCS was set, which
// would say how many Go threads, not PHP threads, to run.
var autoThreads = func() int {
	if os.Getenv("GOMAXPROCS") != "" {
		return runtime.NumCPU()
	}
	return runtime.GOMAXPROCS(0)
}()

// Errors reports a PHP thread that could not be restarted, and
// ErrRestartNeeded (see supervise.go). The engine serves on with the threads
// it has; its owner stops it.
func (e *Engine) Errors() <-chan error { return e.threadErrs }

// Spec is what server.php declared. An extension reads its own part of it
// (Spec.Section) in its start function.
func (e *Engine) Spec() *spec.Spec { return e.spec }

// Logger is the logger the engine was started with (Options.Logger), for
// what an extension logs. It is a function of the package because a Go
// operation is given no engine; there is one engine per process.
func Logger() *slog.Logger { return engine.log }

func (e *Engine) bootThread() {
	cfile := C.CString(e.runtimeFile)
	defer C.free(unsafe.Pointer(cfile))

	var cini *C.char
	if e.phpIni != "" {
		cini = C.CString(e.phpIni)
		defer C.free(unsafe.Pointer(cini))
	}
	cextra := C.CString(e.ini)
	defer C.free(unsafe.Pointer(cextra))
	if e.program {
		e.setProgram()
	}
	// On a thread made in C, as the request threads are: Go takes the calls
	// that a fiber of server.php makes from its own stack only there.
	e.booted(int(C.cairo_boot_start(cfile, cini, C.bool(e.noINI), cextra)))

	<-e.shutdownCh
	e.threadsWG.Wait()
	e.outbox.Close()              // ends collect: no thread is left to send
	status := C.cairo_boot_stop() // cairo_shutdown() on the boot thread, which then ends
	if e.main != nil {
		e.main.status.Store(int32(status))
	}
	os.RemoveAll(filepath.Dir(e.runtimeFile))
	close(e.stopped)
}

func (e *Engine) startThread(t *thread) error {
	cfile := C.CString(e.runtimeFile)
	defer C.free(unsafe.Pointer(cfile))
	// Asleep until it first comes to its loop, whatever a thread before it
	// left under this id.
	t.box.since.Store(0)
	t.box.stretch.Store(0)
	placeIsolated(t)
	if C.cairo_thread_start(C.int(t.id), cfile) != 0 {
		return fmt.Errorf("could not start php thread %d", t.id)
	}
	return nil
}

// Stopping is closed when Shutdown begins: an extension's goroutine that
// lives as long as the engine ends on it.
func (e *Engine) Stopping() <-chan struct{} { return e.shutdownCh }

// Shutdown stops the PHP threads after the work they hold, then shuts PHP
// down. Callers should stop accepting requests first.
func (e *Engine) Shutdown(ctx context.Context) error {
	e.lifeMu.Lock()
	select {
	case <-e.shutdownCh:
		e.lifeMu.Unlock()
		return nil
	default:
	}
	close(e.shutdownCh)
	e.lifeMu.Unlock()
	for i := range e.table {
		if t := e.table[i].Load(); t != nil {
			e.post(t, eventLeave, map[string]string{"type": "shutdown"})
		}
	}
	select {
	case <-e.stopped:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// goPHPLog receives PHP's log lines (errors, warnings, error_log()) from the
// cairo SAPI; syslogType is the syslog priority PHP gives them.
//
//export goPHPLog
func goPHPLog(tid C.int, msg *C.char, syslogType C.int) {
	e := engine
	if e == nil {
		return
	}
	if e.program && e.spec == nil {
		// The program serves nothing yet: it is a script at a terminal.
		fmt.Fprintln(os.Stderr, C.GoString(msg))
		return
	}
	level := slog.LevelInfo
	switch {
	case syslogType <= 3: // LOG_ERR and above
		level = slog.LevelError
	case syslogType == 4: // LOG_WARNING
		level = slog.LevelWarn
	case syslogType == 7: // LOG_DEBUG
		level = slog.LevelDebug
	}
	e.log.Log(context.Background(), level, C.GoString(msg), "source", "php", "thread", int(tid))
}

//export goCairoSpec
func goCairoSpec(tid C.int, data *C.char, n C.int) *C.char {
	e := engine
	raw := C.GoBytes(unsafe.Pointer(data), n)
	if tid < 0 || (e.program && int(tid) == e.main.thread.id) {
		s, err := spec.Parse(raw)
		if err == nil && e.validate != nil {
			err = e.validate(s)
		}
		if err != nil {
			return C.CString(err.Error())
		}
		e.spec, e.rawSpec = s, raw
		if e.program {
			e.bootDone <- nil // the threads start while the program goes on
		}
		return nil
	}
	// A program's thread says nothing when it found other files than the
	// program began with. Alone, an offload thread has the files and no server.
	changed := e.program && len(raw) == 0
	if changed || (!e.spec.Alone && !bytes.Equal(raw, e.rawSpec)) {
		t := e.table[int(tid)].Load()
		t.differs.Store(true)
		if t.place.Load() == placeSpare {
			return C.CString("") // replace or Reload reports it: the thread only has to end
		}
		if e.started.Load() {
			t.outdated.Store(true)
			return C.CString("") // threadExited reports it
		}
		if changed {
			return C.CString("the program's files changed while it started")
		}
		return C.CString(fmt.Sprintf("php thread %d built a different server declaration than the boot thread; server.php must declare the same servers and routes every time it runs", int(tid)))
	}
	return nil
}
