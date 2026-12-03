package test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"sync"
	"testing"
	"time"
)

// examples/request-local: 50 requests on ONE PHP thread each set
// Tenant::$current, wait 200 ms while the others run, and read it back
// from an async() task. Each must see its own value, start from the boot
// value, and the 50 must still run side by side.
func TestRequestLocalStatics(t *testing.T) {
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "../examples/request-local/server.php", "--threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}

	const n = 50
	type result struct {
		Before, After string
		Seen          []string
	}
	results := make([]result, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	start := time.Now()
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Get(fmt.Sprintf("http://%s/tenant?name=t%d", addr, i))
			if err != nil {
				errs[i] = err
				return
			}
			defer resp.Body.Close()
			errs[i] = json.NewDecoder(resp.Body).Decode(&results[i])
		}()
	}
	wg.Wait()
	elapsed := time.Since(start)
	for i, r := range results {
		if errs[i] != nil {
			t.Fatalf("request %d: %v", i, errs[i])
		}
		want := fmt.Sprintf("t%d", i)
		if r.Before != "boot" || r.After != want || len(r.Seen) != 1 || r.Seen[0] != want {
			t.Errorf("request %d: %+v, want before=boot after=%s seen=[%s]", i, r, want, want)
		}
	}
	t.Logf("%d requests with request-local statics, each waiting 200 ms, on 1 PHP thread: %s", n, elapsed.Round(time.Millisecond))
	if elapsed > time.Second {
		t.Errorf("took %s: the requests did not run side by side", elapsed)
	}
}

// A static that server.php passed by reference before registering it
// (sort()) is still each request's own: 20 requests that each add to it
// and wait side by side on one thread see the boot list and their own.
func TestRequestLocalStaticThatWasPassedByReference(t *testing.T) {
	addr := startRequestLocal(t, "fibers")
	const n = 20
	lists := make([][]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() { decode(t, fetchBody(t, fmt.Sprintf("http://%s/features?add=f%d", addr, i)), &lists[i]) })
	}
	wg.Wait()
	for i, got := range lists {
		want := []string{"billing", "search", fmt.Sprintf("f%d", i)}
		if !slices.Equal(got, want) {
			t.Errorf("request %d has %v, want %v", i, got, want)
		}
	}
}

// What a fiber of the app's own (new Fiber) sets is its request's, in each
// mode: the request sees it, and the next request starts from server.php's
// values again.
func TestRequestLocalInAFiberOfTheApp(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated"} {
		t.Run(mode, func(t *testing.T) {
			addr := startRequestLocal(t, mode)
			var own struct {
				Tenant string
				Env    any
			}
			decode(t, fetchBody(t, "http://"+addr+"/fiber?name=acme"), &own)
			if own.Tenant != "acme" || own.Env != "acme" {
				t.Errorf("the request has %+v after its fiber, want acme for both", own)
			}
			var next struct{ Before string }
			decode(t, fetchBody(t, "http://"+addr+"/tenant?name=other"), &next)
			if next.Before != "boot" {
				t.Errorf("the next request started with tenant %q, want boot", next.Before)
			}
			a, err := getEnv("other", addr)
			if err != nil {
				t.Fatal(err)
			}
			checkEnv(t, "other", a)
		})
	}
}
