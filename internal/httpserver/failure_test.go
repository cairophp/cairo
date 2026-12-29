package httpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// failingPHP is an engine that answers no request: each ends with err.
type failingPHP struct{ err error }

func (p failingPHP) DispatchLent(context.Context, wire.Event) ([]byte, []byte, wire.Lent, error) {
	return nil, nil, nil, p.err
}

// refused is the engine's error for a request that waited too long for a
// PHP thread, as this package knows it: by what it says of itself.
type refused struct{}

func (refused) Error() string    { return "waited too long" }
func (refused) Overloaded() bool { return true }

// A request that the engine refused under overload is answered 503 with
// Retry-After, a deadline that passed 504, and a thread that died 500.
// Nothing of the error's text reaches the client.
func TestAnswerOfAFailedRequest(t *testing.T) {
	for name, c := range map[string]struct {
		err    error
		status int
		retry  string
	}{
		"overloaded":         {fmt.Errorf("dispatch: %w", refused{}), http.StatusServiceUnavailable, "1"},
		"deadline":           {context.DeadlineExceeded, http.StatusGatewayTimeout, ""},
		"the thread stopped": {errors.New("cairo: the PHP thread serving this call stopped"), http.StatusInternalServerError, ""},
	} {
		t.Run(name, func(t *testing.T) {
			addr, _ := serveRoute(t, Route{}, failingPHP{c.err}, served{})
			resp, err := http.Get("http://" + addr + "/")
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != c.status || resp.Header.Get("Retry-After") != c.retry {
				t.Errorf("answered %d with Retry-After %q, want %d with %q", resp.StatusCode, resp.Header.Get("Retry-After"), c.status, c.retry)
			}
			if got, want := string(body), http.StatusText(c.status); len(got) > len(want)+2 {
				t.Errorf("the client was told %q", got)
			}
		})
	}
}

// endedPHP is an engine whose request ends with its context, as one whose
// client left does.
type endedPHP struct{}

func (endedPHP) DispatchLent(ctx context.Context, _ wire.Event) ([]byte, []byte, wire.Lent, error) {
	<-ctx.Done()
	return nil, nil, nil, ctx.Err()
}

// A request that ended with nobody to answer it is not answered: net/http
// would send an empty 200 for a handler that returns without a word, and a
// client that only closed its own side reads it.
func TestNoAnswerForARequestThatEnded(t *testing.T) {
	addr, returned := serveRoute(t, Route{}, endedPHP{}, served{})
	conn := request(t, addr, "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
		t.Fatal(err)
	}
	soon(t, "the handler in Go to return", returned)
	_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	if got, err := io.ReadAll(conn); len(got) != 0 || err != nil {
		t.Errorf("the client was sent %q, then %v", got, err)
	}
}
