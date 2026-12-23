package test

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// A Go route of examples/native answers what /nearest answers through PHP,
// and `cairo funcs` lists it with its language.
func TestGoRouteOfTheExample(t *testing.T) {
	needsNative(t)
	out, err := exec.Command(cairoBin, "funcs").Output()
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`geo\.near\s+go route\s+new Cairo\\Http\\GoRoute\('geo\.near'\)`).Match(out) {
		t.Errorf("geo.near is not listed as a Go route:\n%s", out)
	}
	addr := freeAddr()
	base := startScripts(t, addr, []string{"../examples/native/server.php", "--threads", "1", "--offload-threads", "1"},
		[]string{"CAIRO_HTTP=" + addr})
	if err := waitForAnswer(base+"/near/30.0444,31.2357", `{"store":"Zamalek","km":2.4}`+"\n", 5*time.Second); err != nil {
		t.Error(err)
	}
	for path, want := range map[string]string{
		"/near/31.0,30.0": `200 {"store":"Alexandria","km":23.6}`,
		"/near/91,30":     `422 {"error":"out_of_range"}`,
		"/near/north":     `422 {"error":"invalid"}`,
	} {
		if status, raw := body(t, base+path); fmt.Sprintf("%d %s", status, strings.TrimSpace(string(raw))) != want {
			t.Errorf("%s: %d %s, want %s", path, status, raw, want)
		}
	}
}

// nativeRouteServer writes a server file around route, a line of PHP that
// declares routes on $http.
func nativeRouteServer(t *testing.T, addr, route string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "server.php")
	src := fmt.Sprintf(`<?php
use Cairo\App;
use Cairo\Http\GoRoute;
use Cairo\Http\RustRoute;
$app = (new App())->concurrency('isolated')->threads(1);
$http = $app->http(%q);
%s
return $app;
`, addr, route)
	if err := os.WriteFile(file, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	return file
}

// A route says its language, and the server does not start where the
// binary's handler of that name is another language's, or there is none.
func TestNativeRouteLanguageIsChecked(t *testing.T) {
	needsNative(t)
	for route, want := range map[string]string{
		`$http->get('/near/{point}', new RustRoute('geo.near'));`:         "geo.near is a go route, not a rust one: declare it with GoRoute, not RustRoute",
		`$http->get('/x', new GoRoute('geo.nowhere'));`:                   "this binary has no go route geo.nowhere",
		`$http->get('/near/{point}', new GoRoute('geo.near'))->cache(5);`: "cache() is for a route that PHP answers",
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		out, err := exec.CommandContext(ctx, cairoBin, "serve", nativeRouteServer(t, freeAddr(), route)).CombinedOutput()
		cancel()
		if err == nil || !strings.Contains(string(out), want) {
			t.Errorf("%s: err %v, want %q in:\n%s", route, err, want, out)
		}
	}
}

// A Go route takes no PHP thread: while the one thread of an isolated
// server is held by a request that sleeps, the Go route answers at once.
func TestGoRouteNeedsNoPHPThread(t *testing.T) {
	needsNative(t)
	addr := freeAddr()
	base := startScripts(t, addr, []string{nativeRouteServer(t, addr, `
$http->get('/near/{point}', new GoRoute('geo.near'));
$http->get('/sleep', function () { sleep(3); return new Cairo\Http\Response(200, [], 'slept'); });`)}, nil)
	slept := make(chan int, 1)
	go func() {
		resp, err := http.Get(base + "/sleep")
		if err != nil {
			slept <- 0
			return
		}
		resp.Body.Close()
		slept <- resp.StatusCode
	}()
	time.Sleep(300 * time.Millisecond) // the request that sleeps holds the thread
	start := time.Now()
	// geo.near answers without its stores here (the server has no
	// stores.all): what matters is that it answers, and when.
	status, raw := body(t, base+"/near/30.0444,31.2357")
	if took := time.Since(start); took > time.Second {
		t.Errorf("the Go route answered after %s, behind the PHP thread", took)
	}
	if status != http.StatusServiceUnavailable || strings.TrimSpace(string(raw)) != `{"error":"not_ready"}` {
		t.Errorf("geo.near: %d %s", status, raw)
	}
	if got := <-slept; got != http.StatusOK {
		t.Errorf("the request that slept: %d", got)
	}
}
