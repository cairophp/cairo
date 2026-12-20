package httpserver

import (
	"bytes"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/funcs"
)

// A Go route that reads its body gets the time a body has for PHP: a client
// that sends its body a byte now and then is cut once that is over, and the
// handler's read fails, where it would have waited for as long as the
// client liked.
func TestAGoRoutesBodyHasTheTimeAPHPBodyHas(t *testing.T) {
	read := make(chan error, 1)
	r := Route{Path: "/up", native: &funcs.Route{Name: "test.up", Lang: funcs.Go, Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		_, err := io.ReadAll(req.Body)
		read <- err
	})}}
	in := newIntake(defaultInputs, 0, 0)
	in.wait = 300 * time.Millisecond
	srv := httptest.NewServer(nativeHandler(r, in, slog.New(slog.DiscardHandler)))
	t.Cleanup(srv.Close)
	c, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	fmt.Fprint(c, "POST /up HTTP/1.1\r\nHost: x\r\nContent-Length: 100\r\n\r\nx")
	stop := time.AfterFunc(3*time.Second, func() { c.Close() })
	defer stop.Stop()
	select {
	case err := <-read:
		if err == nil {
			t.Error("the handler read a body that never came whole")
		}
	case <-time.After(2 * time.Second):
		t.Error("the handler's read still waits for a client that sends nothing, 2 s after the body's time")
	}
}

// A body that came whole within its time leaves the request alone after it:
// the handler may work on longer than the body had to arrive.
func TestAGoRouteWorksOnAfterItsBody(t *testing.T) {
	r := Route{Path: "/up", native: &funcs.Route{Name: "test.up", Lang: funcs.Go, Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		b, _ := io.ReadAll(req.Body)
		select {
		case <-time.After(600 * time.Millisecond):
			fmt.Fprintf(w, "%d", len(b))
		case <-req.Context().Done():
			http.Error(w, "ended", 500)
		}
	})}}
	in := newIntake(defaultInputs, 0, 0)
	in.wait = 200 * time.Millisecond
	srv := httptest.NewServer(nativeHandler(r, in, slog.New(slog.DiscardHandler)))
	t.Cleanup(srv.Close)
	res, err := http.Post(srv.URL+"/up", "text/plain", strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if string(b) != "5" {
		t.Errorf("got %d %q, want the handler's answer after its body", res.StatusCode, b)
	}
}

// A route that takes its body whole gets the slice the server read and
// counted, to send on as it is (a Rust route), not a reader to copy from.
func TestAWholeBodyIsHandedOverAsRead(t *testing.T) {
	got := make(chan string, 1)
	r := Route{Path: "/up", native: &funcs.Route{Name: "test.up", Lang: funcs.Rust, WholeBody: true, Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		held, ok := req.Body.(interface{ Bytes() []byte })
		if !ok {
			got <- "a reader"
			return
		}
		got <- string(held.Bytes())
	})}}
	srv := httptest.NewServer(nativeHandler(r, newIntake(defaultInputs, 0, 0), slog.New(slog.DiscardHandler)))
	t.Cleanup(srv.Close)
	res, err := http.Post(srv.URL+"/up", "text/plain", strings.NewReader("hello"))
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if b := <-got; b != "hello" {
		t.Errorf("the handler got %s, want the body as the server read it", b)
	}
}

// post is one request with a body, and its status (0: no answer).
func post(url, body string) int {
	res, err := http.Post(url, "text/plain", strings.NewReader(body))
	if err != nil {
		return 0
	}
	res.Body.Close()
	return res.StatusCode
}

// rustLike is a route that does with its body what a Rust route does: it
// waits for a place (until place is closed), has the copy for its function
// counted, lets go of the server's bytes and then runs until done is closed.
func rustLike(place, done chan struct{}, waiting chan<- struct{}) Route {
	return Route{Path: "/up", native: &funcs.Route{Name: "test.up", Lang: funcs.Rust, WholeBody: true, Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		held := req.Body.(interface {
			Copy(http.ResponseWriter) bool
			Drop()
		})
		waiting <- struct{}{}
		<-place
		if !held.Copy(w) {
			return
		}
		held.Drop()
		<-done
	})}}
}

func heldAfter(t *testing.T, in *intake, want int64) {
	t.Helper()
	for deadline := time.Now().Add(2 * time.Second); in.bodies.held.Load() != want; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d bytes held, want %d", in.bodies.held.Load(), want)
		}
	}
}

// A Rust route's body counts once while its call waits for a place and
// twice from then on, for the function's own copy: two bodies that fit the
// budget once are both taken in, the first gets its place and its copy, and
// the second, which finds no room for its copy, is told to come again. All
// of it is given back after the calls.
func TestARustRoutesBodyCountsTwiceOnceItHasAPlace(t *testing.T) {
	waiting := make(chan struct{}, 2)
	places := []chan struct{}{make(chan struct{}), make(chan struct{})}
	done := make(chan struct{})
	in := newIntake(defaultInputs, 1300, 0)
	mux := http.NewServeMux()
	for i := range places {
		mux.Handle(fmt.Sprintf("/up/%d", i), nativeHandler(rustLike(places[i], done, waiting), in, slog.New(slog.DiscardHandler)))
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	open := func(c chan struct{}) {
		select {
		case <-c:
		default:
			close(c)
		}
	}
	t.Cleanup(func() { open(places[0]); open(places[1]); open(done) }) // a test that failed leaves no handler waiting
	body := strings.Repeat("x", 400)
	status := []chan int{make(chan int, 1), make(chan int, 1)}
	for i := range status {
		go func() { status[i] <- post(fmt.Sprintf("%s/up/%d", srv.URL, i), body) }()
		select {
		case <-waiting:
		case s := <-status[i]:
			t.Fatalf("body %d was answered %d while it waited for a place: it is held once", i, s)
		}
	}
	heldAfter(t, in, 800)
	open(places[0])
	heldAfter(t, in, 1200)
	open(places[1])
	if s := <-status[1]; s != http.StatusServiceUnavailable {
		t.Errorf("the second body, with no room for its copy: %d, want 503", s)
	}
	open(done)
	if s := <-status[0]; s != http.StatusOK {
		t.Errorf("the first body: %d", s)
	}
	heldAfter(t, in, 0)
}

// A body that the budget could never hold twice is too large for a Rust
// route, whatever else the server holds: a 503 would have its client come
// again for nothing.
func TestARustRoutesBodyThatNeverFitsTwice(t *testing.T) {
	place, done := make(chan struct{}), make(chan struct{})
	close(place)
	close(done)
	in := newIntake(defaultInputs, 1000, 0)
	srv := httptest.NewServer(nativeHandler(rustLike(place, done, make(chan struct{}, 1)), in, slog.New(slog.DiscardHandler)))
	t.Cleanup(srv.Close)
	if s := post(srv.URL+"/up", strings.Repeat("x", 600)); s != http.StatusRequestEntityTooLarge {
		t.Errorf("a body of 600 bytes with 1000 for all: %d, want 413", s)
	}
	heldAfter(t, in, 0)
}

// The server's own bytes are let go of once the handler has its copy.
func TestAHeldBodyIsDropped(t *testing.T) {
	in := newIntake(defaultInputs, 1000, 0)
	held := &heldBody{Reader: bytes.NewReader([]byte("hello")), b: []byte("hello"), budget: &in.bodies}
	held.Drop()
	if b, _ := io.ReadAll(held); held.Bytes() != nil || len(b) != 0 {
		t.Errorf("after Drop the body still has %q and reads %q", held.Bytes(), b)
	}
}
