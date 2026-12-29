package test

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

// An extension that writes its table of handlers again for every object it
// makes (phpredis does) has a moment in which the table is PHP's own: no
// offset, PHP's free handler. A PHP thread that freed an object in that
// moment, while another made one, skipped the extension's free handler and
// freed memory that was never allocated, and the server died. The objects of
// such a class have a table that the binary owns, so every object that was
// made is freed by its extension, whatever the other threads make meanwhile.
func TestHandlersWrittenForEveryObject(t *testing.T) {
	get := rewrittenServer(t)

	// Eight requests at a time keep both threads making and freeing.
	const requests, each = 8, 400
	var wg sync.WaitGroup
	for i := 0; i < requests; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := get(fmt.Sprintf("/churn?n=%d", each)); err != nil {
				t.Errorf("the server did not answer: %v", err)
			}
		}()
	}
	wg.Wait()
	rewrittenCounts(t, get, requests*each)
}

// The first object of such a class can be one whose create_object makes
// another object of the class on its way: the class has one table of the
// binary's all the same, which every object of it keeps until it is freed.
func TestHandlersWrittenByACreateThatMakesAnother(t *testing.T) {
	get := rewrittenServer(t)
	const pairs = 200
	if _, err := get(fmt.Sprintf("/pairs?n=%d", pairs)); err != nil {
		t.Fatalf("the server did not answer: %v", err)
	}
	if _, err := get("/churn?n=50"); err != nil {
		t.Fatalf("the server did not answer: %v", err)
	}
	rewrittenCounts(t, get, 2*pairs+50)
}

// The first object of a class is made under a lock of the process's. A fatal
// error in the middle of it ends that request alone: the lock is free for
// the next one, on any thread.
func TestHandlersOfAClassWhoseFirstObjectFails(t *testing.T) {
	get := rewrittenServer(t)
	if body, err := get("/failing"); err != nil || strings.Contains(body, "made") {
		t.Fatalf("the first object was no fatal error: %q, %v", body, err)
	}
	answers := make(chan string, 4)
	for i := 0; i < cap(answers); i++ {
		go func() {
			body, err := get("/failing")
			if err != nil {
				body = err.Error()
			}
			answers <- body
		}()
	}
	timeout := time.After(10 * time.Second)
	for i := 0; i < cap(answers); i++ {
		select {
		case body := <-answers:
			if body != "made" {
				t.Errorf("an object after the one that failed: %q", body)
			}
		case <-timeout:
			t.Fatal("a request that makes an object of the class never ended")
		}
	}
}

// A server of the extension beside the test's server file, and how to ask it.
func rewrittenServer(t *testing.T) func(path string) (string, error) {
	t.Helper()
	env := testExtension(t, "handlers")
	addr := freeAddr()
	cmd := exec.Command(cairoBin, "serve", "testdata/handlers-ext/server.php", "--offload-threads", "1")
	cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+addr), env...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	get := func(path string) (string, error) {
		resp, err := http.Get("http://" + addr + path)
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		return string(body), err
	}
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return get
}

// Every object that was made, at least `atLeast` of them, was freed by its
// extension.
func rewrittenCounts(t *testing.T, get func(string) (string, error), atLeast int) {
	t.Helper()
	body, err := get("/counts")
	if err != nil {
		t.Fatalf("the server did not answer: %v", err)
	}
	var counts struct{ Made, Freed int }
	decode(t, body, &counts)
	if counts.Made < atLeast || counts.Freed != counts.Made {
		t.Errorf("%d objects were made and %d were freed by their extension", counts.Made, counts.Freed)
	}
}
