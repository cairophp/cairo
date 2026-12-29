package core

/*
#include <stdlib.h>
#include "mainthread.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

// A program (Options.Program, `cairo run`) is a PHP file that runs once, on
// the thread that booted PHP, as the main of a Go program does: a script, or
// one that makes servers and serves them. The boot thread is then a PHP
// thread with a scheduler of its own (main.php), whose one request is the
// program. When the program first serves, its declaration comes as
// server.php's does, and the request threads start with copies of its
// handlers (maincode.c) while it goes on.

// mainRun is the Go side of that thread.
type mainRun struct {
	thread *thread
	call   int64
	cancel context.CancelFunc
	done   chan struct{} // closed when the program has ended
	status atomic.Int32  // PHP's exit status, once done is closed; its shutdown functions may change it until the engine has stopped

	mu    sync.Mutex
	takes map[os.Signal]int // how many handle a signal in it: pcntl, a channel
}

// poolMain is of the program's thread, which takes no request but itself.
const poolMain pool = 2

//export goMainBegin
func goMainBegin(id *C.longlong) C.int {
	e := engine
	tid, _ := e.allocTid()
	t := e.newThread(tid, poolMain, 0)
	ctx, cancel := context.WithCancel(context.Background())
	m := &mainRun{thread: t, call: e.nextID.Add(1), cancel: cancel, done: make(chan struct{}), takes: map[os.Signal]int{}}
	t.calls[m.call] = &call{id: m.call, thread: t, ctx: ctx}
	e.main = m
	setLook()
	*id = C.longlong(m.call)
	return C.int(tid)
}

//export goMainCancel
func goMainCancel() { engine.main.cancel() }

// setProgram gives the C side the program's arguments, before PHP starts.
// They live as long as the process does.
func (e *Engine) setProgram() {
	argv := make([]*C.char, 0, len(e.args)+1)
	for _, arg := range e.args {
		argv = append(argv, C.CString(arg))
	}
	p := (**C.char)(C.malloc(C.size_t(len(argv)+1) * C.size_t(unsafe.Sizeof(argv[0]))))
	copy(unsafe.Slice(p, len(argv)+1), append(argv, nil))
	binary, _ := os.Executable()
	C.cairo_program_set(C.int(len(argv)), p, C.CString(binary))
}

// booted reports how the boot thread's PHP ended with status: the declare
// phase, or the whole program.
func (e *Engine) booted(status int) {
	switch {
	case e.program && e.spec != nil:
		e.main.status.Store(int32(status))
		close(e.main.done)
	case e.program: // it served nothing
		e.bootDone <- &MainStatus{status}
	case status != 0:
		e.bootDone <- fmt.Errorf("server.php failed during the declare phase (exit status %d)", status)
	case e.spec == nil:
		e.bootDone <- errors.New("server.php did not return a Cairo\\App")
	default:
		e.bootDone <- nil
	}
}

// HasMain reports whether the engine runs a program.
func (e *Engine) HasMain() bool { return e.program }

// MainDone is closed when the program has ended; nil, which nothing ever
// closes, when there is none.
func (e *Engine) MainDone() <-chan struct{} {
	if e.main == nil {
		return nil
	}
	return e.main.done
}

// MainError is how the program ended: nil also while it runs.
func (e *Engine) MainError() error {
	select {
	case <-e.main.done:
		if status := e.main.status.Load(); status != 0 {
			return &MainStatus{int(status)}
		}
	default:
	}
	return nil
}

// ErrProgramChanged is what Errors reports when a PHP thread that starts
// finds other files than the program began with. The threads that run serve
// on; a new process runs the new code.
var ErrProgramChanged = errors.New("the program's files have changed since it began, and it runs once in a process")

// outdated is the error for a thread that found other code on disk.
func (e *Engine) outdated() error {
	if e.program {
		return ErrProgramChanged
	}
	return ErrDeclarationChanged
}

// MainStatus is the end of a program with a status of its own. Start returns
// it, also for status 0, when the program ended and served nothing.
type MainStatus struct{ Status int }

func (s *MainStatus) Error() string { return fmt.Sprintf("the program ended with status %d", s.Status) }

// MainTakes notes that something in the program handles s from now on, or no
// longer does (pcntl_signal(), Cairo\Signal::notify()): Cairo does nothing for
// s while anything does.
func MainTakes(s syscall.Signal, takes bool) {
	if e := engine; e != nil && e.main != nil {
		e.main.mu.Lock()
		if takes {
			e.main.takes[s]++
		} else {
			e.main.takes[s]--
		}
		e.main.mu.Unlock()
	}
}

// MainHandles reports whether the program handles s itself.
func (e *Engine) MainHandles(s os.Signal) bool {
	if e.main == nil {
		return false
	}
	e.main.mu.Lock()
	defer e.main.mu.Unlock()
	return e.main.takes[s] > 0
}

// StopMain asks the program to end, once its servers have stopped, and waits
// until it has or ctx ends.
func (e *Engine) StopMain(ctx context.Context) {
	e.post(e.main.thread, eventOther, map[string]any{"type": "stop"})
	select {
	case <-e.main.done:
	case <-ctx.Done():
		e.log.Warn("the program still runs after the grace time")
	}
}
