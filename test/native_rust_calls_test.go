package test

import (
	"bytes"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Rust calls PHP: the handlers of testdata/handlers, called with
// cairo::call by the tests' Rust library (test/testdata/rustfuncs), from
// inside a function that a request waits for (rprobe.callback) and from
// one that the server starts (rprobe.announce).

// rustHandlersServer serves testdata/handlers on one PHP thread, with a
// binary that has the tests' functions in Go and in Rust.
func rustHandlersServer(t *testing.T, env ...string) string {
	t.Helper()
	needsRust(t)
	return handlersServer(t, "fibers", env...)
}

// A handler that a Rust function calls gets what Rust passed and Rust
// what it returned, and each way the call can fail has its kind.
func TestRustCallsAHandler(t *testing.T) {
	base := rustHandlersServer(t, "CAIRO_SEEN="+filepath.Join(t.TempDir(), "seen"))
	args := map[string]any{"id": 7.0, "tags": []any{"a", "b"}, "paid": true, "note": nil, "total": 9.5}
	got := probe(t, base, "rcallback", map[string]any{"handler": "probe.echo", "args": args})
	if want := map[string]any{"args": args, "deadline": false}; got.Kind != "" || !reflect.DeepEqual(got.Result, want) {
		t.Errorf("probe.echo: %+v, want %v", got, want)
	}
	// Nothing for the handler is an empty array.
	got = probe(t, base, "rcallback", map[string]any{"handler": "probe.echo"})
	if want := map[string]any{"args": []any{}, "deadline": false}; got.Kind != "" || !reflect.DeepEqual(got.Result, want) {
		t.Errorf("probe.echo with nothing: %+v, want %v", got, want)
	}
	for name, tc := range map[string]struct {
		q    map[string]any
		want probed
	}{
		"a result that is null":      {map[string]any{"handler": "probe.nothing"}, probed{}},
		"an exception":               {map[string]any{"handler": "probe.throws"}, probed{Kind: "php", Error: "the handler said no"}},
		"a kind of the app's":        {map[string]any{"handler": "probe.kind"}, probed{Kind: "not_found", Error: "no such order"}},
		"a name not declared":        {map[string]any{"handler": "probe.never"}, probed{Kind: "unknown_handler", Error: "server.php declares no handler named probe.never"}},
		"a name that is none":        {map[string]any{"handler": strings.Repeat("a", 65)}, probed{Kind: "unknown_handler", Error: "no handler has a name of that length"}},
		"a result that is no value":  {map[string]any{"handler": "probe.resource"}, probed{Kind: "result"}},
		"a result that does not fit": {map[string]any{"handler": "probe.echo", "into": "int"}, probed{Kind: "result", Error: "wire: a map where i64 is expected"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := probe(t, base, "rcallback", tc.q)
			if tc.want.Error == "" {
				got.Error = "" // the text is PHP's
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("%+v, want %+v", got, tc.want)
			}
		})
	}

	// A context that PHP ends while the handler runs ends the handler too:
	// the call in Rust is under the context of the function's own call.
	start := time.Now()
	if status, answer := body(t, base+"/rdeadline"); status != 200 || string(answer) != `Cairo\Context\DeadlineExceeded` {
		t.Errorf("/rdeadline: status %d: %s", status, answer)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Errorf("/rdeadline took %s, want its 100 ms", took)
	}
	if err := waitForAnswer(base+"/seen", `{"long":"Cairo\\Context\\DeadlineExceeded"}`, 5*time.Second); err != nil {
		t.Error(err)
	}
}

// A call from Rust suspends only the fiber that waits for the function:
// 50 requests, each in a Rust function that calls a handler which sleeps
// a second, are served by one PHP thread in about a second.
func TestRustHandlerCallsRunSideBySide(t *testing.T) {
	base := rustHandlersServer(t)
	took := every(t, 50, base+"/rcallback?q="+`{"handler":"probe.slow","args":{"s":1,"i":7}}`, `{"result":{"slept":7}}`)
	t.Logf("50 requests, each a Rust function that calls a handler which sleeps a second, on 1 PHP thread: %s", took.Round(time.Millisecond))
	if took > 3*time.Second {
		t.Errorf("took %s: the handlers did not run side by side", took)
	}
}

// Where the request that waits for the function holds what the handler
// needs, its thread or a place of maxInFlight(), the call is refused at
// once, as one of Go's is.
func TestRustCallIsRefusedWhereItWouldWaitForItself(t *testing.T) {
	for name, env := range map[string][]string{
		"isolated":    {"CAIRO_MODE=isolated"},
		"classic":     {"CAIRO_MODE=classic"},
		"maxInFlight": {"CAIRO_IN_FLIGHT=4"},
	} {
		t.Run(name, func(t *testing.T) {
			base := rustHandlersServer(t, env...)
			start := time.Now()
			if got := probe(t, base, "rcallback", map[string]any{"handler": "probe.echo"}); got.Kind != "reentrant" {
				t.Errorf("%+v, want it refused as reentrant", got)
			}
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("refused after %s, want at once", took)
			}
		})
	}
}

// A place among the calls that wait in Rust is not waited for by a call
// that holds one: a Rust function that waits, called from a handler that
// such a function waits for, is refused at once and at any load. Every
// other function is called there, and so is that one from a handler that
// Go called.
func TestRustWaitInsideARustWaitIsRefused(t *testing.T) {
	base := rustHandlersServer(t, "CAIRO_NATIVE_WAITS=1")
	calls := func(fn string, with any) map[string]any {
		return map[string]any{"handler": "probe.calls", "args": map[string]any{"fn": fn, "with": with}}
	}
	start := time.Now()
	if got := probe(t, base, "rcallback", calls("rprobe.wait", map[string]any{"ms": 1})); got.Kind != "reentrant" {
		t.Errorf("a Rust function that waits, from a handler that Rust called: %+v, want it refused as reentrant", got)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("refused after %s, want at once", took)
	}
	// The same from a task under withoutCancel() inside that handler, which
	// the request's end does not end: it is still the handler's.
	start = time.Now()
	detached := map[string]any{"handler": "probe.calls_detached", "args": map[string]any{"fn": "rprobe.wait", "with": map[string]any{"ms": 1}}}
	if got := probe(t, base, "rcallback", detached); got.Kind != "reentrant" {
		t.Errorf("a Rust function that waits, from a task under withoutCancel() of a handler that Rust called: %+v, want it refused as reentrant", got)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("refused after %s, want at once", took)
	}
	for name, tc := range map[string]struct {
		route string
		q     map[string]any
		want  any
	}{
		"a quick Rust function from a handler that Rust called":      {"rcallback", calls("rprobe.add", map[string]any{"a": 2, "b": 3}), 5.0},
		"a Go function that waits from a handler that Rust called":   {"rcallback", calls("probe.wait", map[string]any{"ms": 1}), "waited"},
		"a Rust function that waits from a handler that Go called":   {"callback", calls("rprobe.wait", map[string]any{"ms": 1}), "waited"},
		"a Rust function that waits, after the one that was refused": {"rcallback", map[string]any{"handler": "probe.nothing"}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			if got := probe(t, base, tc.route, tc.q); got.Kind != "" || !reflect.DeepEqual(got.Result, tc.want) {
				t.Errorf("%+v, want %v", got, tc.want)
			}
		})
	}
}

// What a library starts with the server runs once it has started, calls a
// handler at once, and its context ends when the server stops. It is no
// function of PHP's, and where no server runs a call says so.
func TestRustStartRunsWithTheServer(t *testing.T) {
	needsRust(t)
	needsNative(t)
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "testdata/handlers/server.php", "--threads", "1", "--offload-threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_RPROBE_START=probe.note")
	var log bytes.Buffer
	cmd.Stdout, cmd.Stderr = &log, &log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stopped := false
	stop := func() {
		if !stopped {
			stopped = true
			_ = cmd.Process.Signal(os.Interrupt)
			_ = cmd.Wait()
		}
	}
	t.Cleanup(stop)
	if err := waitFor(addr, 20*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	if err := waitForAnswer("http://"+addr+"/seen", `{"notes":["start"]}`, 5*time.Second); err != nil {
		t.Error(err)
	}
	stop()
	if want := `rprobe: 1 note, the server stopped, the context ended, and a call then: Err(Error { kind: "canceled", message: "context canceled" })`; !strings.Contains(log.String(), want) {
		t.Errorf("the log has no %q:\n%s", want, log.String())
	}

	if out, err := exec.Command(cairoBin, "funcs").Output(); err != nil || strings.Contains(string(out), "announce") {
		t.Errorf("cairo funcs lists what the server starts: %v\n%s", err, out)
	}
	code := `var_dump(function_exists('Native\Rprobe\announce'));
		try { Cairo\Native::call('rprobe.announce', []); } catch (Cairo\NativeException $e) { echo $e->kind, "\n"; }
		try { Cairo\Native::call('rprobe.callback', ['handler' => 'probe.echo']); } catch (Cairo\NativeException $e) { echo $e->kind; }`
	if run := runCLI(t, cliRun{args: []string{"php", "-r", code}}); run.stdout != "bool(false)\nunknown\nnot_running" {
		t.Errorf("cairo php: %s%s, want false, unknown and not_running", run.stdout, run.stderr)
	}
}

// The example's watcher: started with the server, it asks PHP what to
// watch, checks it in Rust, and tells PHP of every service that goes down
// or comes back, and of nothing in between.
func TestRustExampleWatches(t *testing.T) {
	needsRust(t)
	up, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { up.Close() })
	// A file, which is read while the server writes it.
	log, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { log.Close() })
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "../examples/native-rust/server.php", "--threads", "1", "--offload-threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "MONITOR_SERVICES=db="+up.Addr().String(), "MONITOR_WATCH_MS=20")
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	logged := func(want string) string {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			raw, err := os.ReadFile(log.Name())
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), want) {
				return string(raw)
			}
			if time.Now().After(deadline) {
				t.Fatalf("the log has no %q:\n%s", want, raw)
			}
		}
	}
	logged("monitor: db is up")
	up.Close()
	if all := logged("monitor: db is down"); strings.Count(all, "monitor: db is") != 2 {
		t.Errorf("PHP was told more than once for each change:\n%s", all)
	}
}
