package test

import (
	"bytes"
	"context"
	"strconv"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// largeAnswers serves testdata/shared/large.php, and returns it with how
// much the C library has given out, in bytes.
func largeAnswers(t *testing.T) (nonblockingServer, func() int64) {
	t.Helper()
	needsNative(t) // probe.malloc_held
	needsMemoryLimit(t)
	if !hasHardLimit(t) {
		t.Skip("this PHP has no hard memory limit, and makes the value before it looks at memory_limit")
	}
	s := serveOnOneThread(t, "testdata/shared/large.php")
	held := func() int64 {
		t.Helper()
		_, got := body(t, "http://"+s.addr+"/held")
		n, err := strconv.ParseInt(string(got), 10, 64)
		if err != nil {
			t.Fatalf("%v\n%s", err, s.logs.String())
		}
		return n
	}
	if held() < 0 {
		t.Skip("the C library does not say how much it has given out")
	}
	return s, held
}

// An answer from Go that is long is copied into memory of the C library,
// from which the PHP thread makes its value. A value that does not fit in
// the thread's memory ends the thread with a fatal error, and that copy goes
// all the same: it stayed for the life of the process, outside every limit,
// as many times as a request asked for it.
func TestAFatalErrorFreesTheAnswerFromGo(t *testing.T) {
	s, held := largeAnswers(t)
	if status, got := body(t, "http://"+s.addr+"/fill"); status != 200 || string(got) != "60" {
		t.Fatalf("/fill: %d %s\n%s", status, got, s.logs.String())
	}
	before := held()
	if status, got := body(t, "http://"+s.addr+"/all"); status != 500 {
		t.Fatalf("/all: %d %.60s, want 500: 60 MB with a hard limit of 32 MiB", status, got)
	}
	if grew := held() - before; grew > 30<<20 {
		t.Errorf("the C library has %d MiB more in use after the request, want the answer's 57 MiB back", grew>>20)
	}
}

// The same for a message of a WebSocket's client.
func TestAFatalErrorFreesTheSocketsMessage(t *testing.T) {
	s, held := largeAnswers(t)
	conn := openSocket(t, s.addr, "/socket", nil)
	if got, err := next(conn); err != nil || got != "ready" {
		t.Fatalf("message = %q (%v)", got, err)
	}
	before := held()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageBinary, bytes.Repeat([]byte("x"), 60_000_000)); err != nil {
		t.Fatal(err)
	}
	if got, err := next(conn); err == nil {
		t.Fatalf("message = %q, want the socket's end: 60 MB with a hard limit of 32 MiB", got)
	}
	if grew := held() - before; grew > 30<<20 {
		t.Errorf("the C library has %d MiB more in use after the message, want its 57 MiB back", grew>>20)
	}
}
