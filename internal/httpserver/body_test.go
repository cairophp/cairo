package httpserver

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i * 7)
	}
	return b
}

func TestReadBody(t *testing.T) {
	in := newIntake(defaultInputs, 0, 0)
	for _, n := range []int{0, 1, chunkedStep - 1, chunkedStep, chunkedStep + 1, bodyStep - 1, bodyStep, bodyStep + 1, 3*bodyStep + 5, 4 * bodyStep} {
		want := pattern(n)
		// With the length declared, and without (chunked).
		for _, body := range []io.Reader{bytes.NewReader(want), io.MultiReader(bytes.NewReader(want))} {
			req := httptest.NewRequest("POST", "/", body)
			got, held, err := in.readBody(httptest.NewRecorder(), req)
			if err != nil || !bytes.Equal(got, want) {
				t.Fatalf("%d bytes (declared %d): got %d bytes, %v", n, req.ContentLength, len(got), err)
			}
			if held < int64(n) || held > 2*int64(max(n, bodyStep)) {
				t.Fatalf("%d bytes took %d from the budget", n, held)
			}
			in.bodies.give(held)
		}
	}
	if left := in.bodies.held.Load(); left != 0 {
		t.Fatalf("%d bytes are still counted after every body was given back", left)
	}
}

// A body that came without its length starts small: as many short ones as
// the budget has room for at chunkedStep each are held at once.
func TestBodyWithoutLengthStartsSmall(t *testing.T) {
	const bodies = 8
	in := newIntake(defaultInputs, bodies*chunkedStep, 0)
	want := pattern(300)
	for range bodies {
		req := httptest.NewRequest("POST", "/", io.MultiReader(bytes.NewReader(want)))
		got, held, err := in.readBody(httptest.NewRecorder(), req)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("got %d bytes, %v", len(got), err)
		}
		if held != chunkedStep {
			t.Fatalf("%d bytes without a length took %d from the budget, want %d", len(want), held, chunkedStep)
		}
	}
	req := httptest.NewRequest("POST", "/", io.MultiReader(bytes.NewReader(want)))
	if _, _, err := in.readBody(httptest.NewRecorder(), req); err != errBodiesFull {
		t.Fatalf("a body past the budget: %v", err)
	}
}

// A body without a length takes from the budget what it fills, doubled as
// it grows: at most twice what the client sent, and no more than its size
// when it ends where a buffer does.
func TestBodyWithoutLengthHoldsAtMostTwiceItsSize(t *testing.T) {
	for _, c := range []struct{ sent, held int }{
		{1, chunkedStep},
		{chunkedStep - 1, chunkedStep},
		{chunkedStep, chunkedStep},
		{chunkedStep + 1, 2 * chunkedStep},
		{2 * chunkedStep, 2 * chunkedStep},
		{2*chunkedStep + 1, 4 * chunkedStep},
		{bodyStep - 1, bodyStep},
		{bodyStep, bodyStep},
		{bodyStep + 1, 2 * bodyStep},
	} {
		in := newIntake(defaultInputs, 0, 0)
		want := pattern(c.sent)
		req := httptest.NewRequest("POST", "/", io.MultiReader(bytes.NewReader(want)))
		got, held, err := in.readBody(httptest.NewRecorder(), req)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("%d bytes: got %d bytes, %v", c.sent, len(got), err)
		}
		if held != int64(c.held) {
			t.Errorf("%d bytes without a length took %d from the budget, want %d", c.sent, held, c.held)
		}
	}
}

// The length is the client's word: a body shorter than it is an error, and
// what Cairo reserved for it stays near what the client sent.
func TestReadBodyDoesNotTrustTheLength(t *testing.T) {
	const sent = 3 * bodyStep
	in := newIntake(defaultInputs, 0, 0)
	req := httptest.NewRequest("POST", "/", io.LimitReader(&countingReader{}, sent))
	req.ContentLength = in.PostMaxSize
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	_, _, err := in.readBody(httptest.NewRecorder(), req)
	runtime.ReadMemStats(&after)
	if err == nil {
		t.Fatal("read a body that ended before its declared length")
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > 4*sent {
		t.Fatalf("allocated %d bytes for a body of %d that declared %d", got, sent, in.PostMaxSize)
	}
	if left := in.bodies.held.Load(); left != 0 {
		t.Fatalf("a body that failed still counts %d bytes", left)
	}
}

func TestReadBodyRefusesALengthPastTheLimit(t *testing.T) {
	in := newIntake(defaultInputs, 0, 0)
	body := &countingReader{}
	req := httptest.NewRequest("POST", "/", body)
	req.ContentLength = in.PostMaxSize + 1
	if _, _, err := in.readBody(httptest.NewRecorder(), req); err == nil {
		t.Fatal("accepted a declared length past the limit")
	}
	if body.n != 0 {
		t.Fatalf("read %d bytes of a body that is refused for its length", body.n)
	}
	w := httptest.NewRecorder()
	if ev := in.newEvent(w, req, Route{ID: 1}, nil); ev != nil || w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("newEvent: status %d, want 413", w.Code)
	}
	// A body with no declared length is cut at the same limit.
	req = httptest.NewRequest("POST", "/", io.MultiReader(io.LimitReader(&countingReader{}, in.PostMaxSize+1)))
	w = httptest.NewRecorder()
	if ev := in.newEvent(w, req, Route{ID: 1}, nil); ev != nil || w.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("chunked: status %d, want 413", w.Code)
	}
}

// The server holds so many bytes of bodies at once and no more: what
// clients send in parallel is refused past it, and a request that ends
// makes room again.
func TestBodiesInFlightAreBounded(t *testing.T) {
	const each = 3 * bodyStep
	in := newIntake(defaultInputs, 2*each, 0)
	post := func() (*event, int) {
		w := httptest.NewRecorder()
		return in.newEvent(w, httptest.NewRequest("POST", "/", bytes.NewReader(pattern(each))), Route{ID: 1}, nil), w.Code
	}
	first, _ := post()
	second, _ := post()
	if first == nil || second == nil {
		t.Fatal("two bodies that fit the budget were refused")
	}
	if ev, code := post(); ev != nil || code != http.StatusServiceUnavailable {
		t.Fatalf("a third body past the budget: status %d, want 503", code)
	}
	first.release()
	first.release() // twice gives back once
	third, _ := post()
	if third == nil {
		t.Fatal("no room after a request ended")
	}
	second.release()
	third.release()
	if left := in.bodies.held.Load(); left != 0 {
		t.Fatalf("%d bytes are still counted after every request ended", left)
	}
}

// A client that sends its head and then nothing is cut off once the time
// for a body has passed, on a server with no read timeout of its own.
func TestBodyHasADeadline(t *testing.T) {
	in := newIntake(defaultInputs, 0, 0)
	in.wait = 50 * time.Millisecond
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if ev := in.newEvent(w, req, Route{ID: 1}, nil); ev != nil {
			ev.release()
			t.Error("a body that never came was read")
		}
	}))
	defer srv.Close()
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprint(conn, "POST / HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\nabc")
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	status, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil || !strings.Contains(status, "400") {
		t.Fatalf("answer %q, %v: want a 400 once the wait for the body is over", status, err)
	}
}
