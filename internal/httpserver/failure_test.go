package httpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"testing"

	"github.com/cairophp/cairo/internal/wire"
)

// failingPHP is an engine that answers no request: each ends with err.
type failingPHP struct{ err error }

func (p failingPHP) DispatchLent(context.Context, wire.Event) ([]byte, []byte, func(), error) {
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
