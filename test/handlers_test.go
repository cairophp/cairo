package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Go calls PHP: the handlers that a server.php declares with
// $app->handle(), called with cairo.Call by the tests' Go code
// (test/probe/calls.go), which the routes of testdata/handlers reach.

// handlersServer serves testdata/handlers on one PHP thread.
func handlersServer(t *testing.T, mode string, env ...string) string {
	t.Helper()
	needsNative(t)
	addr := freeAddr()
	return startScripts(t, addr, []string{"testdata/handlers/server.php", "--threads", "1", "--offload-threads", "1"},
		append([]string{"CAIRO_HTTP=" + addr, "CAIRO_MODE=" + mode}, env...))
}

// probed is what a route of testdata/handlers answers: the result of the
// native function behind it, or the kind and text of its failure.
type probed struct {
	Result any    `json:"result"`
	Kind   string `json:"kind"`
	Error  string `json:"error"`
}

func probe(t *testing.T, base, route string, q map[string]any) probed {
	t.Helper()
	raw, err := json.Marshal(q)
	if err != nil {
		t.Fatal(err)
	}
	status, answer := body(t, base+"/"+route+"?q="+url.QueryEscape(string(raw)))
	var p probed
	if err := json.Unmarshal(answer, &p); err != nil || status != http.StatusOK {
		t.Fatalf("%s %s: status %d: %.300s", route, raw, status, answer)
	}
	return p
}

// kicked has Go make the calls q describes on goroutines of its own, and
// returns how long all of them took and how each ended.
func kicked(t *testing.T, base string, q map[string]any) (time.Duration, []map[string]any) {
	t.Helper()
	started := probe(t, base, "kick", q)
	if started.Kind != "" {
		t.Fatalf("kick: %s: %s", started.Kind, started.Error)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		run, _ := probe(t, base, "kicked", map[string]any{"id": started.Result}).Result.(map[string]any)
		if run["done"] == true {
			var outcomes []map[string]any
			for _, o := range run["outcomes"].([]any) {
				outcomes = append(outcomes, o.(map[string]any))
			}
			return time.Duration(run["ms"].(float64)) * time.Millisecond, outcomes
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("the calls of %v did not end", q)
	return 0, nil
}

// A handler call suspends only its fiber: 50 calls whose handlers each
// sleep a second are answered by one PHP thread in about a second.
func TestHandlerCallsRunSideBySide(t *testing.T) {
	base := handlersServer(t, "fibers")
	took, outcomes := kicked(t, base, map[string]any{"handler": "probe.slow", "n": 50, "args": map[string]any{"s": 1}})
	t.Logf("50 handler calls, each a second of PHP's sleep, on 1 PHP thread: %s", took)
	if took > 3*time.Second {
		t.Errorf("took %s: the handlers did not run side by side", took)
	}
	for i, o := range outcomes {
		if want := map[string]any{"result": map[string]any{"slept": float64(i)}}; !reflect.DeepEqual(o, want) {
			t.Errorf("call %d: %v, want %v", i, o, want)
		}
	}
}

// In every mode a handler gets what Go passed and Go what it returned,
// and each way a call can fail has its kind.
func TestHandlerCallsInEveryMode(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		t.Run(mode, func(t *testing.T) {
			base := handlersServer(t, mode, "CAIRO_SEEN="+filepath.Join(t.TempDir(), "seen"))
			args := map[string]any{"id": 7.0, "tags": []any{"a", "b"}, "paid": true, "note": nil, "total": 9.5}
			_, outcomes := kicked(t, base, map[string]any{"handler": "probe.echo", "n": 3, "args": args, "timeout_ms": 5000})
			for i, o := range outcomes {
				args["i"] = float64(i)
				if want := map[string]any{"result": map[string]any{"args": args, "deadline": true}}; !reflect.DeepEqual(o, want) {
					t.Errorf("probe.echo %d: %v, want %v", i, o, want)
				}
			}
			for name, tc := range map[string]struct {
				q    map[string]any
				want map[string]any
			}{
				"no deadline":                {map[string]any{"handler": "probe.nothing"}, map[string]any{"result": nil}},
				"an exception":               {map[string]any{"handler": "probe.throws"}, map[string]any{"result": nil, "kind": "php", "error": "the handler said no"}},
				"a kind of the app's":        {map[string]any{"handler": "probe.kind"}, map[string]any{"result": nil, "kind": "not_found", "error": "no such order"}},
				"a name not declared":        {map[string]any{"handler": "probe.never"}, map[string]any{"result": nil, "kind": "unknown_handler", "error": "server.php declares no handler named probe.never"}},
				"a result that is no value":  {map[string]any{"handler": "probe.resource"}, map[string]any{"result": nil, "kind": "result"}},
				"a result that does not fit": {map[string]any{"handler": "probe.echo", "into": "int"}, map[string]any{"result": nil, "kind": "result"}},
				"the caller's deadline":      {map[string]any{"handler": "probe.long", "timeout_ms": 100}, map[string]any{"result": nil, "kind": "context", "error": "context deadline exceeded"}},
			} {
				t.Run(name, func(t *testing.T) {
					took, outcomes := kicked(t, base, tc.q)
					got := outcomes[0]
					if _, ok := tc.want["error"]; !ok {
						delete(got, "error") // the text is the decoder's
					}
					if !reflect.DeepEqual(got, tc.want) {
						t.Errorf("%v, want %v", got, tc.want)
					}
					if took > 5*time.Second {
						t.Errorf("took %s", took)
					}
				})
			}
			// The handler whose caller gave up was ended in PHP, by the deadline.
			if err := waitForAnswer(base+"/seen", `{"long":"Cairo\\Context\\DeadlineExceeded"}`, 5*time.Second); err != nil {
				t.Error(err)
			}
		})
	}
}

// A call from inside a native function works where the request that waits
// for the function holds nothing the handler needs, and is refused at once
// where it does: a thread that serves one request at a time, a place of
// maxInFlight(). A function that holds its PHP thread never can.
func TestHandlerCalledFromInsideAFunction(t *testing.T) {
	reentrant := func(t *testing.T, base, route string) {
		t.Helper()
		start := time.Now()
		if got := probe(t, base, route, map[string]any{"handler": "probe.echo"}); got.Kind != "reentrant" {
			t.Errorf("/%s: %+v, want it refused as reentrant", route, got)
		}
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("/%s was refused after %s, want at once", route, took)
		}
	}
	t.Run("fibers", func(t *testing.T) {
		base := handlersServer(t, "fibers")
		got := probe(t, base, "callback", map[string]any{"handler": "probe.echo", "args": map[string]any{"id": 7}})
		if want := map[string]any{"args": map[string]any{"id": 7.0}, "deadline": false}; got.Kind != "" || !reflect.DeepEqual(got.Result, want) {
			t.Errorf("/callback: %+v, want %v", got, want)
		}
		// A failure of the handler is the function's to pass on.
		if got := probe(t, base, "callback", map[string]any{"handler": "probe.kind"}); got.Kind != "not_found" {
			t.Errorf("/callback of probe.kind: %+v, want the kind not_found", got)
		}
		reentrant(t, base, "quickback")
	})
	for name, env := range map[string][]string{
		"isolated":    {"CAIRO_MODE=isolated"},
		"classic":     {"CAIRO_MODE=classic"},
		"maxInFlight": {"CAIRO_IN_FLIGHT=4"},
	} {
		t.Run(name, func(t *testing.T) {
			base := handlersServer(t, "fibers", env...)
			reentrant(t, base, "callback")
			reentrant(t, base, "quickback")
			// Go's own calls are served as before.
			if _, outcomes := kicked(t, base, map[string]any{"handler": "probe.nothing"}); len(outcomes[0]) != 1 {
				t.Errorf("probe.nothing: %v", outcomes[0])
			}
		})
	}
}

// What cairo.OnStart registered runs once the server has started, can call
// a handler at once, and its context ends when the server stops. The slow
// log names a handler call by its handler.
func TestOnStartRunsWithTheServer(t *testing.T) {
	needsNative(t)
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "testdata/handlers/server.php", "--threads", "1", "--offload-threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_PROBE_START=probe.note", "CAIRO_SLOW=1")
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
	base := "http://" + addr
	if err := waitForAnswer(base+"/seen", `{"notes":["OnStart"]}`, 5*time.Second); err != nil {
		t.Error(err)
	}
	kicked(t, base, map[string]any{"handler": "probe.slow", "args": map[string]any{"s": 0.2}})
	stop()
	for _, want := range []string{"probe: the server stopped, OnStart's context ended, and a call then: the server is stopping, and the handler probe.note was not called", "route=handler:probe.slow"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("the log has no %q:\n%s", want, log.String())
		}
	}
}

// A declaration refuses a name that is none and a name declared twice, and
// where no server runs a call says so.
func TestHandlersAreDeclaredByName(t *testing.T) {
	needsNative(t)
	for name, want := range map[string]string{
		"Orders.Paid":           "is not a handler's name",
		"orders..paid":          "is not a handler's name",
		"fn:orders":             "is not a handler's name",
		strings.Repeat("a", 65): "is not a handler's name",
		"orders.paid":           "declared twice",
	} {
		code := fmt.Sprintf(`$app = (new Cairo\App())->handle('orders.paid', fn () => 1); try { $app->handle(%q, fn () => 1); echo 'taken'; } catch (LogicException $e) { echo $e->getMessage(); }`, name)
		if run := runCLI(t, cliRun{args: []string{"php", "-r", code}}); !strings.Contains(run.stdout, want) {
			t.Errorf("handle(%q): %s%s, want %q", name, run.stdout, run.stderr, want)
		}
	}
	code := `try { Cairo\Native::call('probe.callback', ['handler' => 'probe.echo']); } catch (Cairo\NativeException $e) { echo $e->kind; }`
	if run := runCLI(t, cliRun{args: []string{"php", "-r", code}}); run.stdout != "not_running" {
		t.Errorf("cairo php: %s%s, want not_running", run.stdout, run.stderr)
	}
}
