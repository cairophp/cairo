package test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// needsNative skips a test where the binary has no native functions of the
// tests (CAIRO_TEST_BIN): one built without the tag examplefuncs and without
// the module test/testdata/gomodule. CAIRO_TEST_NATIVE=1 says that it has
// them, and a binary without is then a failure.
func needsNative(t *testing.T) {
	t.Helper()
	out, err := exec.Command(cairoBin, "funcs").Output()
	if err != nil {
		t.Fatalf("cairo funcs: %v", err)
	}
	if strings.Contains(string(out), "probe.echo") {
		return
	}
	if os.Getenv("CAIRO_TEST_NATIVE") != "" {
		t.Fatalf("CAIRO_TEST_NATIVE is set and the binary has no native functions of the tests:\n%s", out)
	}
	t.Skip("the binary has no native functions of the tests")
}

// vectors is the wire format's examples, for the checks in PHP.
func vectors(t *testing.T) string {
	t.Helper()
	path, err := filepath.Abs("../internal/wire/testdata/vectors.txt")
	if err != nil {
		t.Fatal(err)
	}
	return "CAIRO_VECTORS=" + path
}

// passed fails the test for each check of testdata/native/checks.php that
// raw, its answer, says went wrong.
func passed(t *testing.T, raw []byte) {
	t.Helper()
	var got struct {
		Checked int      `json:"checked"`
		Wrong   []string `json:"wrong"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%.300s: %v", raw, err)
	}
	if got.Checked < 100 {
		t.Errorf("%d checks ran", got.Checked)
	}
	for _, wrong := range got.Wrong {
		t.Error(wrong)
	}
}

func body(t *testing.T, url string) (int, []byte) {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, raw
}

// `cairo funcs` lists what the binary has: each name, where it runs and
// its types.
func TestNativeFunctionsAreListed(t *testing.T) {
	needsNative(t)
	out, err := exec.Command(cairoBin, "funcs").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"geo.distance  ", "quick  geo.Points -> float64", "geo.geocode  ", "waits  geo.Query -> geo.Place",
		`Native\Geo\distance($from, $to)`, `Native\Geo\geocode($q)`} {
		if !strings.Contains(string(out), want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

// PHP values cross to a native function and back as they are, each way a
// call fails has its kind, only a registered name can be called, and the
// decoder in C reads the wire format's examples as the one in Go does:
// wherever PHP code runs.
func TestNativeFunctionsInEveryMode(t *testing.T) {
	needsNative(t)
	serve := func(t *testing.T, mode string) string {
		addr := freeAddr()
		return startScripts(t, addr, []string{"testdata/native/server.php", "--threads", "1", "--offload-threads", "1"},
			[]string{"CAIRO_HTTP=" + addr, "CAIRO_MODE=" + mode, vectors(t)})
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
		base := startScripts(t, addr, []string{"testdata/native/site", "--listen", addr, "--threads", "1", "--offload-threads", "1"}, []string{vectors(t)})
		for range 2 { // the thread serves in C from its second request on
			status, raw := body(t, base+"/checks.php")
			if status != http.StatusOK {
				t.Fatalf("status %d: %.300s", status, raw)
			}
			passed(t, raw)
		}
	})
	t.Run("cairo php", func(t *testing.T) {
		run := runCLI(t, cliRun{args: []string{"php", "testdata/native/site/checks.php"}, env: []string{vectors(t)}})
		if run.status != 0 {
			t.Fatalf("status %d: %s", run.status, run.stderr)
		}
		passed(t, []byte(run.stdout))
	})
}

// A native function that waits suspends only the fiber that called it: 50
// requests that each wait a second in Go, for a service that takes that
// long, are served by one PHP thread in about a second.
func TestNativeFunctionSuspendsOnlyItsFiber(t *testing.T) {
	needsNative(t)
	geocoder := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") == "Atlantis" {
			http.NotFound(w, r)
			return
		}
		time.Sleep(time.Second)
		fmt.Fprintf(w, `{"name":%q,"lat":30.0444,"lng":31.2357}`, r.URL.Query().Get("q"))
	}))
	t.Cleanup(geocoder.Close)
	addr := freeAddr()
	base := startScripts(t, addr, []string{"../examples/native/server.php", "--threads", "1", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr, "GEOCODER_URL=" + geocoder.URL})

	const n = 50
	start := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Get(fmt.Sprintf("%s/geocode?q=place+%d", base, i))
			if err != nil {
				errs <- err
				return
			}
			defer resp.Body.Close()
			raw, _ := io.ReadAll(resp.Body)
			if want := fmt.Sprintf(`{"name":"place %d","lat":30.0444,"lng":31.2357}`, i); resp.StatusCode != 200 || string(raw) != want {
				errs <- fmt.Errorf("status %d: %s, want %s", resp.StatusCode, raw, want)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	took := time.Since(start)
	t.Logf("%d requests, each a second in a native function, on 1 PHP thread: %s", n, took.Round(time.Millisecond))
	if took > 3*time.Second {
		t.Errorf("took %s: the calls were not concurrent", took)
	}

	// Go has the stores from PHP's handler once the server has started.
	if err := waitForAnswer(base+"/nearest?to=30.0444,31.2357", `{"store":"Zamalek","km":2.4}`, 5*time.Second); err != nil {
		t.Error(err)
	}
	// A quick function and the kinds of the example's failures.
	for path, want := range map[string]string{
		"/distance?from=30.0444,31.2357&to=31.2001,29.9187": `200 {"km":180}`,
		"/distance?from=30.0444,31.2357&to=north":           `422 {"error":"out_of_range"}`,
		"/nearest?to=31.0,30.0":                             `200 {"store":"Alexandria","km":23.6}`,
		"/nearest?to=north":                                 `422 {"error":"out_of_range"}`,
		"/geocode?q=Atlantis":                               `404 {"error":"not_found"}`,
		"/geocode":                                          `422 {"error":"invalid"}`,
	} {
		if status, raw := body(t, base+path); fmt.Sprintf("%d %s", status, raw) != want {
			t.Errorf("%s: %d %s, want %s", path, status, raw, want)
		}
	}
}

// The context of a native function that waits is its request's: at the
// request's deadline the call it makes ends in Go, PHP gets the deadline's
// exception, and the thread serves on.
func TestNativeFunctionEndsWithItsRequest(t *testing.T) {
	needsNative(t)
	ended := make(chan struct{}, 1)
	geocoder := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done(): // Go closed its connection: the call was ended
			ended <- struct{}{}
		case <-time.After(20 * time.Second):
		}
	}))
	t.Cleanup(geocoder.Close)
	addr := freeAddr()
	base := startScripts(t, addr, []string{"../examples/native/server.php", "--threads", "1", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr, "GEOCODER_URL=" + geocoder.URL, "CAIRO_TIMEOUT=0.3"})
	start := time.Now()
	if status, raw := body(t, base+"/geocode?q=Cairo"); status != http.StatusGatewayTimeout {
		t.Fatalf("status %d: %s, want 504", status, raw)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the 504 came after %s, with a deadline of 0.3 s", took)
	}
	select {
	case <-ended:
	case <-time.After(5 * time.Second):
		t.Error("the call that the function made in Go was not ended with its request")
	}
	if status, raw := body(t, base+"/distance?from=0,0&to=0,1"); status != 200 || string(raw) != `{"km":111.2}` {
		t.Errorf("after the deadline: %d %s", status, raw)
	}
}

// A context that PHP made ends the call under it, by its deadline and by
// cancel(). After its request's context has ended, a function that waits is
// refused, a quick one runs, and withoutCancel() gives cleanup a call that
// waits.
func TestNativeFunctionsUnderPHPContexts(t *testing.T) {
	needsNative(t)
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/native/server.php", "--threads", "1", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr, vectors(t)})
	_, raw := body(t, base+"/contexts")
	var got struct {
		Timeout, Cancel, After string
		Seconds                float64
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	if got.Timeout != `Cairo\Context\DeadlineExceeded` || got.Cancel != `Cairo\Context\Canceled` || got.After != "waited" || got.Seconds > 2 {
		t.Errorf("/contexts: %s", raw)
	}

	gone := &http.Client{Timeout: 200 * time.Millisecond}
	if resp, err := gone.Get(base + "/left"); err == nil {
		resp.Body.Close()
		t.Fatal("/left answered a client that waits 0.2 s")
	}
	want := `{"ended":"Cairo\\Context\\Canceled: context canceled","quick":"returned 'fine'","cleanup":"returned 'waited'"}`
	deadline := time.Now().Add(5 * time.Second)
	for raw = nil; string(raw) != want && time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		_, raw = body(t, base+"/seen")
	}
	if string(raw) != want {
		t.Errorf("after the client left: %s, want %s", raw, want)
	}
}

// A function that does not look at its context holds neither the client
// nor the thread past the request's deadline: the client has its 504 then,
// and the thread serves other requests while the function is still at it.
func TestNativeFunctionThatIgnoresItsContext(t *testing.T) {
	needsNative(t)
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/native/server.php", "--threads", "1", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr, "CAIRO_TIMEOUT=0.3"})
	start := time.Now()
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
// call: the request gets an exception, and a call that waits beside it on
// the same thread gets its result.
func TestNativeResultPastMemoryLimitFailsAlone(t *testing.T) {
	needsNative(t)
	needsMemoryLimit(t)
	ini := filepath.Join(t.TempDir(), "php.ini")
	if err := os.WriteFile(ini, []byte("memory_limit = 8M\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	addr := freeAddr()
	base := startScripts(t, addr, []string{"testdata/native/server.php", "--threads", "1", "--offload-threads", "1", "--php-ini", ini},
		[]string{"CAIRO_HTTP=" + addr})
	status, raw := body(t, base+"/big")
	if want := `{"big":"internal: cairo: an event does not fit in memory_limit","beside":"waited"}`; status != 200 || string(raw) != want {
		t.Errorf("%d %s, want %s", status, raw, want)
	}
}
