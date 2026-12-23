package test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// needsRust skips a test where the binary has no native functions in Rust
// (test/testdata/rustfuncs): one built without the tag rust.
// CAIRO_TEST_RUST=1 has the tests build them in, and a binary without is
// then a failure.
func needsRust(t *testing.T) {
	t.Helper()
	out, err := exec.Command(cairoBin, "funcs").Output()
	if err != nil {
		t.Fatalf("cairo funcs: %v", err)
	}
	if strings.Contains(string(out), "rprobe.same") {
		return
	}
	if os.Getenv("CAIRO_TEST_RUST") != "" {
		t.Fatalf("CAIRO_TEST_RUST is set and the binary has no Rust functions of the tests:\n%s", out)
	}
	t.Skip("the binary has no Rust functions of the tests")
}

// `cairo funcs` lists a Rust function as it lists one of Go's: its name,
// where it runs, its types in Rust and the PHP function it is. And the
// stubs declare it.
func TestRustFunctionsAreListed(t *testing.T) {
	needsRust(t)
	out, err := exec.Command(cairoBin, "funcs").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"monitor.uptime  ", "quick  Counts -> f64", "monitor.check  ", "waits  Target -> Check",
		`Native\Monitor\check($host, $port, $timeout_ms)`, "quick  Halved -> Option<i64>", "geo.distance  "} {
		if !strings.Contains(string(out), want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	dir := t.TempDir()
	if out, err := exec.Command(cairoBin, "funcs", "--stubs", dir).CombinedOutput(); err != nil {
		t.Fatalf("cairo funcs --stubs: %v\n%s", err, out)
	}
	stub, err := os.ReadFile(filepath.Join(dir, "Native", "Monitor", "functions.php"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"namespace Native\\Monitor;", "function check(string $host, int $port, ?int $timeout_ms = null): mixed", "function uptime(int $up, int $total): float"} {
		if !strings.Contains(string(stub), want) {
			t.Errorf("no %q in the stubs:\n%s", want, stub)
		}
	}
}

// PHP values cross to a Rust function and back, each way a call fails has
// its kind, numbers alone answer as the packed call does and PHP checks a
// call as it checks any function's: wherever PHP code runs.
func TestRustFunctionsInEveryMode(t *testing.T) {
	needsRust(t)
	serve := func(t *testing.T, mode string) string {
		addr := freeAddr()
		return startScripts(t, addr, []string{"testdata/native-rust/server.php", "--threads", "1", "--offload-threads", "1"},
			[]string{"CAIRO_HTTP=" + addr, "CAIRO_MODE=" + mode})
	}
	for mode, paths := range map[string][]string{
		"fibers":   {"/checks", "/offload", "/world"},
		"isolated": {"/checks"},
		"classic":  {"/checks", "/checks.php"},
	} {
		t.Run(mode, func(t *testing.T) {
			base := serve(t, mode)
			for _, path := range paths {
				t.Run(path, func(t *testing.T) {
					status, raw := body(t, base+path)
					if status != http.StatusOK {
						t.Fatalf("status %d: %.300s", status, raw)
					}
					passed(t, raw)
				})
			}
		})
	}
	t.Run("a folder with no declaration", func(t *testing.T) {
		addr := freeAddr()
		base := startScripts(t, addr, []string{"testdata/native-rust/site", "--listen", addr, "--threads", "1", "--offload-threads", "1"}, nil)
		for range 2 { // the thread serves in C from its second request on
			status, raw := body(t, base+"/checks.php")
			if status != http.StatusOK {
				t.Fatalf("status %d: %.300s", status, raw)
			}
			passed(t, raw)
		}
	})
	t.Run("cairo php", func(t *testing.T) {
		run := runCLI(t, cliRun{args: []string{"php", "testdata/native-rust/site/checks.php"}})
		if run.status != 0 {
			t.Fatalf("status %d: %s", run.status, run.stderr)
		}
		passed(t, []byte(run.stdout))
	})
}

// every answers n requests of url at once and returns how long all of
// them took. Each must answer 200 with want.
func every(t *testing.T, n int, url, want string) time.Duration {
	t.Helper()
	start := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Get(url)
			if err != nil {
				errs <- err
				return
			}
			defer resp.Body.Close()
			if raw, _ := io.ReadAll(resp.Body); resp.StatusCode != 200 || string(raw) != want {
				errs <- fmt.Errorf("status %d: %s, want %s", resp.StatusCode, raw, want)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	return time.Since(start)
}

// A Rust function that waits suspends only the fiber that called it: 50
// requests that each wait a second in Rust are served by one PHP thread
// in about a second.
func TestRustFunctionSuspendsOnlyItsFiber(t *testing.T) {
	needsRust(t)
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/native-rust/server.php", "--threads", "1", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr})
	took := every(t, 50, base+"/wait?ms=1000", "waited")
	t.Logf("50 requests, each a second in a Rust function, on 1 PHP thread: %s", took.Round(time.Millisecond))
	if took > 3*time.Second {
		t.Errorf("took %s: the calls were not concurrent", took)
	}
}

// The calls that wait in Rust at one time are bounded, because each holds
// a thread: with two places, six calls of 300 ms take three rounds, each
// gets its answer, and the PHP thread serves quick calls meanwhile.
func TestRustWaitsAreBounded(t *testing.T) {
	needsRust(t)
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/native-rust/server.php", "--threads", "1", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr, "CAIRO_NATIVE_WAITS=2"})
	beside := make(chan error, 1)
	go func() {
		time.Sleep(100 * time.Millisecond) // while both places are taken
		asked := time.Now()
		resp, err := http.Get(base + "/quick")
		if err == nil {
			resp.Body.Close()
			if took := time.Since(asked); took > 250*time.Millisecond {
				err = fmt.Errorf("a quick call beside the waits took %s", took)
			}
		}
		beside <- err
	}()
	took := every(t, 6, base+"/wait?ms=300", "waited")
	if took < 850*time.Millisecond || took > 3*time.Second {
		t.Errorf("six calls of 300 ms with two places took %s, want about 900 ms", took)
	}
	if err := <-beside; err != nil {
		t.Error(err)
	}
}

// A Rust function sees the context of its call: the request's deadline,
// a shorter one that PHP made, and its end, by a deadline and by
// cancel(), which PHP gets as the context's exception.
func TestRustFunctionsUnderPHPContexts(t *testing.T) {
	needsRust(t)
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/native-rust/server.php", "--threads", "1", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr, "CAIRO_TIMEOUT=5"})
	_, raw := body(t, base+"/contexts")
	type seen struct {
		Deadline  bool
		Remaining *int `json:"remaining_ms"`
		Done      bool
	}
	var got struct {
		Request, Shorter       seen
		Timeout, Cancel, After string
		Seconds                float64
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if r := got.Request; !r.Deadline || r.Remaining == nil || *r.Remaining < 3000 || *r.Remaining > 5000 || r.Done {
		t.Errorf("under the request's deadline of 5 s: %s", raw)
	}
	if s := got.Shorter; !s.Deadline || s.Remaining == nil || *s.Remaining < 100 || *s.Remaining > 500 || s.Done {
		t.Errorf("under a context of 0.5 s: %s", raw)
	}
	if got.Timeout != `Cairo\Context\DeadlineExceeded` || got.Cancel != `Cairo\Context\Canceled` || got.After != "waited" || got.Seconds > 2 {
		t.Errorf("/contexts: %s", raw)
	}
}

// At its request's deadline a Rust function that waits is told (done()),
// PHP gets the deadline's exception, and the thread serves on. One that
// does not look at its context holds neither the client nor the thread.
func TestRustFunctionEndsWithItsRequest(t *testing.T) {
	needsRust(t)
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/native-rust/server.php", "--threads", "1", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr, "CAIRO_TIMEOUT=0.3", "CAIRO_NATIVE_WAITS=1"})
	start := time.Now()
	if status, raw := body(t, base+"/wait?ms=20000"); status != http.StatusGatewayTimeout {
		t.Fatalf("status %d: %s, want 504", status, raw)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the 504 came after %s, with a deadline of 0.3 s", took)
	}
	// The one place is free again once the function saw its context end:
	// a function that waited its 20 s out would hold it.
	start = time.Now()
	if status, raw := body(t, base+"/wait?ms=10"); status != 200 || string(raw) != "waited" {
		t.Errorf("after the deadline: %d %s", status, raw)
	}
	if took := time.Since(start); took > time.Second {
		t.Errorf("the next call had its place after %s", took)
	}

	start = time.Now()
	if status, raw := body(t, base+"/stubborn"); status != http.StatusGatewayTimeout {
		t.Fatalf("status %d: %s, want 504", status, raw)
	}
	if took := time.Since(start); took > 1500*time.Millisecond {
		t.Errorf("the 504 came after %s: the function sleeps 2 s and the deadline is 0.3 s", took)
	}
	for time.Since(start) < 2500*time.Millisecond { // while it sleeps, and after it returned
		asked := time.Now()
		if status, raw := body(t, base+"/quick"); status != 200 || string(raw) != "fine" || time.Since(asked) > time.Second {
			t.Fatalf("beside the function: %d %s after %s", status, raw, time.Since(asked))
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// A result that the thread's memory_limit has no room for fails its own
// call, and a call that waits beside it on the same thread gets its
// result.
func TestRustResultPastMemoryLimitFailsAlone(t *testing.T) {
	needsRust(t)
	needsMemoryLimit(t)
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("memory_limit = 8M\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/native-rust/server.php", "--threads", "1", "--offload-threads", "1", "--php-ini", ini},
		[]string{"CAIRO_HTTP=" + addr})
	status, raw := body(t, base+"/big")
	if want := `{"big":"internal: cairo: an event does not fit in memory_limit","beside":"waited"}`; status != 200 || string(raw) != want {
		t.Errorf("%d %s, want %s", status, raw, want)
	}
}

// examples/native-rust: a status page whose checks wait in Rust side by
// side, on one PHP thread.
func TestRustExample(t *testing.T) {
	needsRust(t)
	up, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { up.Close() })
	down, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := down.Addr().String()
	down.Close() // nothing listens there any more
	addr := freeAddr()
	base := startScripts(t, addr, []string{"../examples/native-rust/server.php", "--threads", "1", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr, "MONITOR_SERVICES=db=" + up.Addr().String() + ",cache=" + closed + ",not an entry"})

	_, raw := body(t, base+"/status")
	var status struct {
		Services map[string]bool
		Uptime   float64
		Median   *float64 `json:"median_ms"`
	}
	if err := json.Unmarshal(raw, &status); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if len(status.Services) != 2 || !status.Services["db"] || status.Services["cache"] || status.Uptime != 50 || status.Median == nil {
		t.Errorf("/status: %s", raw)
	}
	for path, want := range map[string]string{
		"/check?service=db":          `200 {"up":true}`,
		"/check?service=cache":       `200 {"up":false}`,
		"/check?service=127.0.0.1":   `404 {"error":"unknown_service"}`,
		"/check":                     `404 {"error":"unknown_service"}`,
		"/uptime?up=998&total=1000":  `200 {"uptime":99.8}`,
		"/uptime?up=3&total=2":       `422 {"error":"invalid"}`,
		"/uptime?up=nine&total=some": `422 {"error":"invalid"}`,
	} {
		if status, raw := body(t, base+path); fmt.Sprintf("%d %s", status, raw) != want {
			t.Errorf("%s: %d %s, want %s", path, status, raw, want)
		}
	}
}

// A static binary has 128 thread keys for the process (musl), and from
// PHP 8.5 on each PHP thread takes three of them, until none is left.
// Rust's standard library needs one, which the crate takes as the library
// starts: taken when a thread first needed it, the binary's functions that
// start with the server raced with the PHP threads for it, and a server
// with this many threads sometimes ended there.
func TestRustLibraryBesideManyPHPThreads(t *testing.T) {
	needsRust(t)
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/native-rust/server.php", "--threads", "64", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr})
	status, raw := body(t, base+"/checks")
	if status != http.StatusOK {
		t.Fatalf("status %d: %.300s", status, raw)
	}
	passed(t, raw)
}
