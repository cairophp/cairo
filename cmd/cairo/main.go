// Command cairo runs PHP applications whose HTTP and gRPC servers are declared
// in PHP and served by Go.
//
//	cairo serve server.php [--threads N] [--offload-threads N]
//	cairo serve public/ [--listen :8080]
//	cairo run [--mode fiber|isolated|classic] server.php
//	cairo php artisan migrate
package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cairophp/cairo/codegen"
	"github.com/cairophp/cairo/config"
	"github.com/cairophp/cairo/internal/adminserver"
	"github.com/cairophp/cairo/internal/core"
	"github.com/cairophp/cairo/internal/filewatch"
	"github.com/cairophp/cairo/internal/grpcserver"
	"github.com/cairophp/cairo/internal/httpserver"
	"github.com/cairophp/cairo/internal/sapi" // the extensions: each joins the core from its init()
	"github.com/cairophp/cairo/internal/spec"
	"github.com/cairophp/cairo/internal/telemetry"
)

// version is set at build time: -ldflags "-X main.version=v0.1.0".
var version = "dev"

// plainEntry is what the PHP threads of cairo serve run in place of the
// server file: it declares what the file declares, or, for a folder or a
// script that declares nothing, serves the scripts in classic mode.
const plainEntry = `Cairo\Internal\Plain::entry`

func main() {
	if args, ok := phpCommand(os.Args, os.Stdin); ok {
		exit(php(args, typedCairoPHP(os.Args)))
	}
	if err := run(os.Args[1:]); err != nil && !errors.Is(err, flag.ErrHelp) { // -h: the flags are printed
		if ended := (*core.MainStatus)(nil); !errors.As(err, &ended) { // a program says itself why it ended
			fmt.Fprintln(os.Stderr, "cairo:", err)
		}
		exit(statusOf(err))
	}
	exit(0)
}

// beforeExit runs when the process ends on its own, the way main ends it.
// Only the binary that counts what PHP runs has something to do then
// (pgo_generate.go).
var beforeExit = func() {}

func exit(code int) {
	beforeExit()
	os.Exit(code)
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage:
  cairo run [options] <file.php | dir> [args...]
                           runs any PHP file once, from top to bottom: a script, or a server that
                           it starts itself. The options of cairo serve and PHP's -d, -r, -l, -i,
                           -m, -v stand before the file, what follows it is the file's own ($argv).
                           "-" reads the script from standard input; a folder is served as a site
  cairo run --mode fiber|isolated|classic [options] <file.php | dir>
                           how its servers run requests: many at once on a PHP thread (the
                           default), one at a time, or each in a fresh PHP as PHP-FPM does (the
                           default of a folder). With classic, a file that makes no servers is
                           served too: each request runs it
  cairo serve [server.php] [--config cairo.yml] [--threads N] [--offload-threads N] [--grace 30s] [--drain 0s]
                           [--php-ini FILE] [--time-slice 5ms] [--race] [--watch] [--watch-path PATH]...
                           with no file, the app.entry of cairo.yml in the current directory,
                           whose settings and servers the App starts from
  cairo serve <dir | script.php> [--listen :8080] [--timeout 30s] [--compress] [...]
                           a folder, or a PHP file that declares no Cairo\App and makes no
                           servers, is served as PHP-FPM serves it: classic mode, each request
                           runs its script
  cairo php [options] <file.php> [args...]    PHP's command line (cairo php -h)
  cairo gen [--out DIR] [-I DIR]... <file.proto>...
  cairo funcs [--stubs DIR]                   the native functions compiled into this binary,
                                              or their PHP functions as stubs for IDEs
  cairo skills publish [--laravel] [--symfony] [--dir DIR]...
                                              the skills that tell coding agents how to build on
                                              this release, into .agents/skills and .claude/skills
  cairo admin <info|stats|config|reload|drain|stop|logs [-f]> [--socket PATH]
                                              the admin API of the running server of the
                                              cairo.yml here, on its Unix socket
  cairo version`)
}

// commands are Cairo's own: run dispatches on them, and phpCommand never
// takes one for a script, whatever file of its name the directory holds.
var commands = map[string]func([]string) error{
	"help":    help,
	"-h":      help,
	"--help":  help,
	"version": func([]string) error { printVersion(); return nil },
	"serve":   func(args []string) error { return serve(args, false) },
	"run":     runCommand,
	"gen":     gen,
	"funcs":   listFuncs,
	"skills":  publishSkills,
	"admin":   adminCommand,
}

func help([]string) error {
	usage()
	return nil
}

func run(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("missing command")
	}
	command, ok := commands[args[0]]
	if !ok {
		usage()
		return fmt.Errorf("unknown command %q", args[0])
	}
	return command(args[1:])
}

type multiFlag []string

func (m *multiFlag) String() string     { return strings.Join(*m, ",") }
func (m *multiFlag) Set(v string) error { *m = append(*m, v); return nil }

// gen writes PHP message classes and service interfaces for .proto files.
func gen(args []string) error {
	fs := flag.NewFlagSet("gen", flag.ContinueOnError)
	out := fs.String("out", "gen", "output directory")
	var includes multiFlag
	fs.Var(&includes, "I", "import path for .proto imports (repeatable)")
	// Accept flags before and after the files.
	var protos, rest []string
	for _, a := range args {
		if strings.HasSuffix(a, ".proto") && !strings.HasPrefix(a, "-") {
			protos = append(protos, a)
		} else {
			rest = append(rest, a)
		}
	}
	if err := fs.Parse(rest); err != nil {
		return err
	}
	protos = append(protos, fs.Args()...)
	if len(protos) == 0 {
		usage()
		return errors.New("gen: no .proto files")
	}
	files, err := codegen.Generate(protos, codegen.Options{ImportPaths: includes})
	if err != nil {
		return err
	}
	if err := codegen.Write(*out, files); err != nil {
		return err
	}
	fmt.Printf("cairo gen: wrote %d files to %s (require %s/autoload.php)\n", len(files), *out, *out)
	return nil
}

type server interface {
	Addr() string
	Serve() error
	Shutdown(context.Context) error
}

// declarations is the servers that server.php declared.
type declarations struct {
	http []httpserver.Declaration
	grpc []grpcserver.Declaration
}

// read takes the servers out of what server.php declared and checks them.
// One Claims goes through all of them: no two servers, of any kind, share a
// listen address or a handler id.
func (d *declarations) read(s *spec.Spec) error {
	var claims spec.Claims
	var err error
	if d.http, err = httpserver.Declared(s, &claims); err != nil {
		return err
	}
	if d.grpc, err = grpcserver.Declared(s, &claims); err != nil {
		return err
	}
	if len(d.http)+len(d.grpc) == 0 {
		return errors.New("server.php declared no servers: call $app->http(...) or $app->grpc(...)")
	}
	return nil
}

// metrics reports whether a server declared a metrics endpoint.
func (d *declarations) metrics() bool {
	for _, h := range d.http {
		if h.MetricsPath != "" {
			return true
		}
	}
	return false
}

// serve runs an app's servers. With program, FILE is a program (`cairo run`):
// a script, or one that makes its servers and serves them itself.
func serve(args []string, program bool) error {
	name := "serve"
	if program {
		name = "run"
	}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	threads := fs.Int("threads", 0, "PHP request threads (overrides server.php; default: one per CPU core)")
	offloadThreads := fs.Int("offload-threads", 0, "PHP threads for Cairo\\offload() jobs, which then load the app at the start (overrides server.php; default: one per CPU core, each loading the app at its first job)")
	grace := fs.Duration("grace", 30*time.Second, "how long to wait for in-flight requests on shutdown")
	drain := fs.Duration("drain", 0, "how long to keep serving after a stop signal while the readiness endpoint answers 503")
	phpIni := fs.String("php-ini", os.Getenv("CAIRO_PHP_INI"), "php.ini file or directory (default: $PHPRC, then PHP's own search; also CAIRO_PHP_INI)")
	watching := fs.Bool("watch", false, "reload the PHP code when a file changes (development)")
	mode := addModeFlag(fs)
	listen := fs.String("listen", "", "the address to serve a folder or a plain script on (default :8080; a declaration names its own)")
	timeout := fs.Duration("timeout", 0, "a request deadline for a folder or a plain script: past it the script stops and the client gets 504 (default: none)")
	compress := fs.Bool("compress", false, "compress the answers of a folder or a plain script (zstd, gzip), as $http->compress() does for a declaration")
	hugePages := fs.Bool("huge-pages", !config.Off(os.Getenv("CAIRO_HUGE_PAGES")), "run Cairo's code and opcache's memory on 2 MiB pages (also CAIRO_HUGE_PAGES=off, no, false or 0, any case)")
	schedBatch := fs.Bool("sched-batch", !config.Off(os.Getenv("CAIRO_SCHED_BATCH")), "run the server's threads under Linux's batch policy, so that a thread that wakes waits for a free CPU instead of interrupting PHP (also CAIRO_SCHED_BATCH=off, no, false or 0, any case)")
	timeSlice := fs.String("time-slice", os.Getenv("CAIRO_TIME_SLICE"), "for how long a request computes before the thread's other requests get their turn, such as 10ms; 0 for until it waits (overrides server.php; also CAIRO_TIME_SLICE)")
	race := fs.Bool("race", raceFromEnv(), "report the static properties, and the properties of shared objects, that requests race for, and exit with status 66 when one was found; for development and tests, PHP's JIT is off with it (overrides server.php; also CAIRO_RACE=on, or off, no, false or 0)")
	configFile := fs.String("config", "", "the cairo.yml to go by (default: cairo.yml in the current directory; also CAIRO_CONFIG)")
	adminFlag := fs.String("admin-socket", "", "where the admin API listens: auto, a path, or off, no, false or 0 (any case) for none (default: cairo.yml's admin.socket, auto; off without a cairo.yml)")
	var watched multiFlag
	fs.Var(&watched, "watch-path", "a directory or file for --watch to look at instead of the server file's directory (repeatable; implies --watch)")
	var defines defineFlag
	fs.Var(&defines, "d", "a php.ini setting, name=value (repeatable)")
	file, script, err := fileAndArguments(fs, args, program)
	if err != nil {
		return err
	}
	proj, err := project{}, error(nil)
	if program {
		proj, err = runProject(*configFile, file)
	} else {
		proj, err = loadProject(*configFile)
	}
	if err != nil {
		return err
	}
	file = cmp.Or(file, proj.entry(), "server.php")
	if program, err = isProgram(program && !mode.servesFile(), file); err != nil {
		return err
	}
	if err := mode.fits(file); err != nil {
		return err
	}
	if !program && len(script) > 0 {
		if err := noArguments(file, script); err != nil {
			return err
		}
	}
	if program && noScheduler() {
		run := core.CLI{Args: append([]string{file}, script...), NoScheduler: true}
		run.INIPath, run.NoINI, run.INI = proj.ini(*phpIni)
		run.INI += string(defines)
		return withoutScheduler(fs, run)
	}
	*grace = proj.duration(fs, "grace", *grace, limit(proj, func(l config.Limits) *config.Duration { return l.Grace }))
	*drain = proj.duration(fs, "drain", *drain, limit(proj, func(l config.Limits) *config.Duration { return l.Drain }))

	if *timeout < 0 {
		return fmt.Errorf("--timeout %s: must not be negative", *timeout)
	}
	if *timeSlice != "" {
		slice, err := time.ParseDuration(*timeSlice)
		if err != nil || slice < 0 || slice > time.Minute {
			return fmt.Errorf("--time-slice %s: a time such as 10ms, a minute at most, or 0", *timeSlice)
		}
		sapi.TimeSlice(slice)
	}
	path, err := filepath.Abs(file)
	if err != nil {
		return err
	}
	logs := adminserver.NewLogs()
	log := slog.New(slog.NewTextHandler(io.MultiWriter(os.Stderr, logs), nil))
	proj.warnVersions(log)
	if moved, known := sapi.HugeCodeAsked(); known && moved != *hugePages {
		log.Warn("--huge-pages was read in two ways: Cairo's code is placed before the flags are read, by every --huge-pages on the command line, the value of another flag included; write it as an argument of its own",
			"code", moved, "opcache", *hugePages)
	}
	listenInFile := proj.listen(*listen)
	races := newRaceDetector(fs, *race, proj)
	var decls declarations
	validate := func(s *spec.Spec) error {
		if ((*listen != "" && !listenInFile) || *timeout != 0 || *compress) && !s.Entry {
			return fmt.Errorf("--listen, --timeout and --compress are for a folder or a plain script, or --listen for the first server of cairo.yml: %s declares its own", file)
		}
		if err := decls.read(s); err != nil {
			return err
		}
		return races.check(s)
	}
	// --watch looks at the files before PHP reads them: a change made while
	// the threads boot is one it sees.
	var watchRoots []string
	var seen filewatch.Snapshot
	if *watching || len(watched) > 0 {
		if watchRoots, err = watchPaths(file, watched); err != nil {
			return err
		}
		watchRoots = append(watchRoots, proj.settings()...)
		if seen, err = filewatch.Scan(watchRoots); err != nil {
			return fmt.Errorf("watch: %w", err)
		}
	}
	if *hugePages {
		sapi.HugePages()
	}
	if *schedBatch {
		if err := sapi.SchedBatch(); err != nil {
			log.Warn("the server's threads keep the normal scheduling policy", "error", err)
		}
	}
	iniPath, noINI, iniLines := proj.ini(*phpIni)
	entryListen := *listen
	if listenInFile {
		entryListen = "" // the file's server has it
	}
	served := newServed(&decls, *grace, log)
	entry := plainEntry
	if program {
		entry = ""
	}
	engine, err := core.Start(core.Options{
		ServerFile: file, Threads: *threads, OffloadThreads: *offloadThreads, Logger: log, Validate: validate,
		PHPIni: iniPath, NoINI: noINI, INI: iniLines + string(defines) + races.start(), Config: mode.in(proj.declaration()),
		Entry: entry, EntryArgs: map[string]any{"path": path, "listen": entryListen, "timeout": timeout.Seconds(), "compress": *compress},
		Program: program, Args: append([]string{file}, script...),
	})
	if races.declared {
		return races.restart()
	}
	if err != nil { // also a script that has ended
		if program && nextChange(watchRoots, seen, log, err) {
			return races.restart()
		}
		return cmp.Or(ended(err), races.end())
	}
	// Whatever fails from here on, PHP is shut down: a server that could
	// not listen leaves no thread and no file of the runtime behind. After
	// the shutdown below this one finds nothing to do.
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), *grace)
		defer cancel()
		_ = engine.Shutdown(ctx)
	}()
	if engine.Spec().Entry {
		log.Info("serving scripts with no declaration, as PHP-FPM does", "path", path)
	}

	tel, err := telemetry.Start(context.Background(), telemetry.Options{
		Spec: engine.Spec(), Metrics: decls.metrics(), Log: log,
		Threads: func() telemetry.Threads { return telemetry.Threads(engine.Stats()) },
	})
	if err != nil {
		return err
	}

	served.start(engine, tel)
	if !engine.HasMain() { // a program serves its own
		if err := served.all(); err != nil {
			return err
		}
	}

	// The signals are ours before a server answers (begin, below, a
	// program's servers too): a client that sees the server up may stop it at
	// once, and Go's default for SIGTERM is to die without the drain.
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM)
	restart := make(chan struct{}, 1)
	closeAdmin := startAdmin(proj.adminSocket(*adminFlag, file), &running{
		proj: proj, entry: path, engine: engine, tel: tel, decls: &decls, started: time.Now(), restart: restart, log: log,
		config: configOf(proj, iniPath, noINI, flagsGiven(fs)),
	}, logs)
	defer closeAdmin()
	reloadOnSignal(engine, log, restart)
	errs := served.begin()
	if watchRoots != nil {
		watchCtx, stopWatching := context.WithCancel(context.Background())
		defer stopWatching()
		watch(watchCtx, engine, log, watchRoots, seen, proj.settings(), restart)
		log.Info("watching for changes", "paths", strings.Join(watchRoots, ", "))
	}

	var runErr error
	restarting, byItself, signaled := false, false, false
wait:
	select {
	case <-engine.MainDone():
		log.Info("the program has ended")
		runErr, byItself = engine.MainError(), true
	case <-served.ended: // StopMain waits for its status
		log.Info("the program has ended")
		byItself = true
	case got := <-sig:
		signaled = true
		if engine.MainHandles(got) {
			goto wait // and it ends by itself
		}
		log.Info("shutting down", "signal", got.String())
		tel.Drain()
		keepServing(*drain, sig)
	case <-restart:
		restarting = true
	case runErr = <-errs:
	case runErr = <-engine.Errors():
		// A thread that starts finds the code on disk changed, or opcache
		// has to restart its cache: a new process serves either.
		if errors.Is(runErr, core.ErrRestartNeeded) || errors.Is(runErr, core.ErrDeclarationChanged) || errors.Is(runErr, core.ErrProgramChanged) {
			log.Warn("restarting in place", "because", runErr)
			restarting, runErr = true, nil
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), *grace)
	defer cancel()
	stopServers(ctx, served.close())
	close(served.down)
	if engine.HasMain() {
		engine.StopMain(ctx)
	}
	if err := engine.Shutdown(ctx); err != nil {
		log.Warn("php shutdown", "err", err)
	}
	if status := (*core.MainStatus)(nil); engine.HasMain() && (runErr == nil || errors.As(runErr, &status)) {
		runErr = engine.MainError() // now that its shutdown functions have run
	}
	served.removeUploads()
	// The last spans get a few seconds: a collector that is down must not
	// hold the process for the rest of the grace time.
	flush, cancelFlush := context.WithTimeout(ctx, 5*time.Second)
	defer cancelFlush()
	if err := tel.Shutdown(flush); err != nil {
		log.Warn("telemetry shutdown", "err", err)
	}
	finishTLS(ctx)
	if !stopAsked(sig) && !signaled && (restarting || byItself && nextChange(watchRoots, seen, log, runErr)) {
		return races.restart()
	}
	return cmp.Or(ended(runErr), races.end())
}
