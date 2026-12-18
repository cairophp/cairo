package httpserver

import (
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

// A Rust route's body counts twice against the bodies the server holds,
// once for the server's copy and once for the function's own, while the
// call runs: where two bodies of a Go route fit, the second of a Rust route
// is refused with a 503. All of it is given back after the calls.
func TestARustRoutesBodyCountsTwice(t *testing.T) {
	for _, tc := range []struct {
		lang funcs.Lang
		want int
	}{{funcs.Go, http.StatusOK}, {funcs.Rust, http.StatusServiceUnavailable}} {
		t.Run(string(tc.lang), func(t *testing.T) {
			inside, release := make(chan struct{}, 2), make(chan struct{})
			r := Route{Path: "/up", native: &funcs.Route{Name: "test.up", Lang: tc.lang, WholeBody: true, Handler: http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				inside <- struct{}{}
				<-release
			})}}
			in := newIntake(defaultInputs, 1000, 0)
			srv := httptest.NewServer(nativeHandler(r, in, slog.New(slog.DiscardHandler)))
			t.Cleanup(srv.Close)
			body := strings.Repeat("x", 400)
			first := make(chan int, 1)
			go func() {
				res, err := http.Post(srv.URL+"/up", "text/plain", strings.NewReader(body))
				if err != nil {
					first <- 0
					return
				}
				res.Body.Close()
				first <- res.StatusCode
			}()
			<-inside // the first call runs, its body held
			second := make(chan int, 1)
			go func() {
				res, err := http.Post(srv.URL+"/up", "text/plain", strings.NewReader(body))
				if err != nil {
					second <- 0
					return
				}
				res.Body.Close()
				second <- res.StatusCode
			}()
			select {
			case <-inside:
				close(release)
				if s := <-second; s != tc.want {
					t.Errorf("the second body: %d, want %d", s, tc.want)
				}
			case s := <-second:
				close(release)
				if s != tc.want {
					t.Errorf("the second body: %d, want %d", s, tc.want)
				}
			}
			if s := <-first; s != http.StatusOK {
				t.Errorf("the first body: %d", s)
			}
			for deadline := time.Now().Add(2 * time.Second); in.bodies.held.Load() != 0; time.Sleep(10 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatalf("%d bytes still held after the calls", in.bodies.held.Load())
				}
			}
		})
	}
}
