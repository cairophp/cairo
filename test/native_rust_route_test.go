package test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The Rust route of examples/native-rust answers with no PHP, and `cairo
// funcs` lists it with its language.
func TestRustRouteOfTheExample(t *testing.T) {
	needsRust(t)
	out, err := exec.Command(cairoBin, "funcs").Output()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`monitor\.badge\s+rust route\s+new Cairo\\Http\\RustRoute\('monitor\.badge'\)`).Match(out) {
		t.Errorf("monitor.badge is not listed as a Rust route:\n%s", out)
	}
	addr := freeAddr()
	base := startScripts(t, addr, []string{"../examples/native-rust/server.php", "--threads", "1", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr})
	for path, want := range map[string]struct {
		status      int
		kind, holds string
	}{
		"/badge/998/1000": {200, "image/svg+xml", "uptime 99.8%"},
		"/badge/5/4":      {422, "text/plain", "invalid counts"},
		"/badge/x/4":      {404, "text/plain", "not found"},
		// A path parameter that is not UTF-8 has no &str in Rust.
		"/badge/%FF/4": {400, "text/plain; charset=utf-8", "Bad Request"},
	} {
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != want.status || resp.Header.Get("Content-Type") != want.kind || !strings.Contains(string(raw), want.holds) {
			t.Errorf("%s: %d %q %s, want %v", path, resp.StatusCode, resp.Header.Get("Content-Type"), raw, want)
		}
	}
}

// A Rust route says its language as a Go route does.
func TestRustRouteLanguageIsChecked(t *testing.T) {
	needsRust(t)
	route := `$http->get('/badge/{up}/{total}', new GoRoute('monitor.badge'));`
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, cairoBin, "serve", nativeRouteServer(t, freeAddr(), route)).CombinedOutput()
	want := "monitor.badge is a rust route, not a go one: declare it with RustRoute, not GoRoute"
	if err == nil || !strings.Contains(string(out), want) {
		t.Errorf("err %v, want %q in:\n%s", err, want, out)
	}
}

// What a Rust route is given of the request, and what it answers: its
// status, its headers (a name twice is two headers) and its body, with
// the length Go writes.
func TestRustRouteSeesTheRequest(t *testing.T) {
	needsRust(t)
	addr := freeAddr()
	base := startScripts(t, addr, []string{nativeRouteServer(t, addr, `
$http->post('/orders/{id}', new RustRoute('rprobe.echo'));
$http->get('/files/{rest...}', new RustRoute('rprobe.echo'));
$http->get('/panics', new RustRoute('rprobe.panics'));
$http->get('/ok', fn () => new Cairo\Http\Response(200, [], 'ok'));`)}, nil)
	req, _ := http.NewRequest(http.MethodPost, base+"/orders/7?x=1", strings.NewReader("12345"))
	req.Header.Set("X-Probe", "café")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	var seen map[string]any
	if err := json.Unmarshal(raw, &seen); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	want := map[string]any{"method": "POST", "path": "/orders/7", "query": "x=1", "version": "HTTP/1.1",
		"host": strings.TrimPrefix(base, "http://"), "probe": "café", "id": "7", "rest": nil, "body": float64(5)}
	for k, v := range want {
		if seen[k] != v {
			t.Errorf("%s: %v, want %v (all: %s)", k, seen[k], v, raw)
		}
	}
	if resp.StatusCode != http.StatusCreated || strings.Join(resp.Header.Values("X-Seen"), ",") != "one,two" ||
		resp.ContentLength != int64(len(raw)) {
		t.Errorf("status %d, X-Seen %v, length %d of %d", resp.StatusCode, resp.Header.Values("X-Seen"), resp.ContentLength, len(raw))
	}

	if status, raw := body(t, base+"/files/a/b%20c.txt"); status != http.StatusCreated || !strings.Contains(string(raw), `"rest":"a/b c.txt"`) {
		t.Errorf("/files: %d %s", status, raw)
	}
	// A panic is the request's 500, and the server answers the next one.
	for range 2 {
		if status, _ := body(t, base+"/panics"); status != http.StatusInternalServerError {
			t.Errorf("/panics: %d", status)
		}
	}
	if status, _ := body(t, base+"/ok"); status != http.StatusOK {
		t.Errorf("/ok after the panics: %d", status)
	}
}

// A Rust route takes no PHP thread, and its function is told when the
// request's context ends.
func TestRustRouteNeedsNoPHPThread(t *testing.T) {
	needsRust(t)
	addr := freeAddr()
	base := startScripts(t, addr, []string{nativeRouteServer(t, addr, `
$http->use(Cairo\Middleware::timeout(0.5));
$http->get('/orders/{id}', new RustRoute('rprobe.echo'));
$http->get('/waits', new RustRoute('rprobe.waits'));
$http->get('/sleep', function () { sleep(3); return new Cairo\Http\Response(200, [], 'slept'); });`)}, nil)
	slept := make(chan struct{})
	go func() {
		defer close(slept)
		if resp, err := http.Get(base + "/sleep"); err == nil {
			resp.Body.Close()
		}
	}()
	time.Sleep(300 * time.Millisecond) // the request that sleeps holds the thread
	start := time.Now()
	if status, _ := body(t, base+"/orders/2"); status != http.StatusCreated || time.Since(start) > time.Second {
		t.Errorf("the Rust route answered %d after %s, behind the PHP thread", status, time.Since(start))
	}
	// The function waits until it is told, and answers what it likes then:
	// the deadline is a context's, as for a Go route, not an answer of
	// Cairo's.
	start = time.Now()
	status, raw := body(t, base+"/waits")
	waited, _ := strconv.Atoi(string(raw))
	if took := time.Since(start); took > 2*time.Second || status != http.StatusOK || waited < 400 {
		t.Errorf("/waits answered %d %q after %s: its context ends at 0.5 s", status, raw, took)
	}
	<-slept
}
