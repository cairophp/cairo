package test

import (
	"context"
	"net/http"
	"net/http/httptrace"
	"net/textproto"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// A thread that was replaced at maxRequests() lives until the requests it
// holds have ended, and a client can hold one for as long as it likes. Only
// as many of them as the pool has threads may do so at a time (here one):
// with the first still held, the thread after it serves on past its limit,
// and is replaced when the first has left.
func TestRecycledThreadsThatDrainHaveABound(t *testing.T) {
	addr := freeAddr()
	logs := &syncBuffer{}
	cmd := exec.Command(cairoBin, "serve", "../examples/supervise/server.php", "--threads", "1", "--offload-threads", "1")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_MAX_REQUESTS=3")
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	t.Cleanup(func() {
		client.CloseIdleConnections()
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	boot := func() string {
		_, id := classicGet(t, client, "http://"+addr+"/boot")
		return id
	}
	// until asks for /boot until ok says so, and returns the last answer.
	until := func(what string, ok func(id string) bool) string {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); {
			if id := boot(); ok(id) {
				return id
			}
		}
		t.Fatalf("%s: not within 10s\n%s", what, logs.String())
		return ""
	}

	// The first request of the server, which its first thread holds.
	ctx, leave := context.WithCancel(context.Background())
	defer leave()
	holder, held := make(chan string, 1), make(chan struct{})
	trace := &httptrace.ClientTrace{Got1xxResponse: func(_ int, h textproto.MIMEHeader) error {
		holder <- h.Get("X-Boot")
		return nil
	}}
	go func() {
		defer close(held)
		req, _ := http.NewRequestWithContext(httptrace.WithClientTrace(ctx, trace), http.MethodGet, "http://"+addr+"/held", nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			resp.Body.Close()
		}
	}()
	var first string
	select {
	case first = <-holder:
	case <-time.After(10 * time.Second):
		t.Fatal("/held was not taken within 10s")
	}
	second := until("the first thread is replaced", func(id string) bool { return id != first })
	until("the second thread reaches its limit", func(string) bool {
		return strings.Contains(logs.String(), "php thread not recycled yet")
	})
	for deadline := time.Now().Add(500 * time.Millisecond); time.Now().Before(deadline); {
		if id := boot(); id != second {
			t.Fatalf("a third thread (%s) serves while the first still holds a request\n%s", id, logs.String())
		}
	}
	if n := strings.Count(logs.String(), "recycling php thread"); n != 1 {
		t.Errorf("%d threads were replaced while the first held a request, want 1", n)
	}

	leave()
	<-held
	until("the second thread is replaced once the first has left", func(id string) bool { return id != second })
}
