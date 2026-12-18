package httpserver

import (
	"io"
	"net/http"
	"strconv"
	"sync"
	"testing"
)

// A handler that set Content-Type to nil asks net/http for no type and no
// sniffing; compressing its answer must not give it one either.
func TestATypeTheHandlerTookAwayIsNotSniffed(t *testing.T) {
	body := "<html><script>alert(1)</script>" + page
	h := compressing(t, Compression{}, func(w http.ResponseWriter, _ *http.Request) {
		w.Header()["Content-Type"] = nil
		w.Header().Set("Content-Length", strconv.Itoa(len(body)))
		_, _ = io.WriteString(w, body)
	})
	res := serve(h, get("/", "Accept-Encoding", "gzip"))
	if ct, enc := res.Header.Get("Content-Type"), res.Header.Get("Content-Encoding"); ct != "" || enc != "" {
		t.Errorf("Content-Type %q, Content-Encoding %q: want neither", ct, enc)
	}
	if plain(t, res) != body {
		t.Error("the body is not what was written")
	}
}

// Streams hold an encoder each for as long as they last: past maxStreams at
// once, one leaves uncompressed, and once one has ended the next is
// compressed again.
func TestStreamsPastTheBoundLeaveUncompressed(t *testing.T) {
	release := make(chan struct{})
	started := make(chan struct{}, maxStreams)
	h := compressing(t, Compression{}, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		_, _ = io.WriteString(w, page)
		w.(http.Flusher).Flush()
		if r.URL.Path == "/held" {
			started <- struct{}{}
			<-release
		}
	})
	var wg sync.WaitGroup
	for range maxStreams {
		wg.Add(1)
		go func() {
			defer wg.Done()
			serve(h, get("/held", "Accept-Encoding", "gzip"))
		}()
	}
	for range maxStreams {
		<-started
	}
	if enc := serve(h, get("/", "Accept-Encoding", "gzip")).Header.Get("Content-Encoding"); enc != "" {
		t.Errorf("with %d streams open, one more left as %q, want uncompressed", maxStreams, enc)
	}
	close(release)
	wg.Wait()
	if enc := serve(h, get("/", "Accept-Encoding", "gzip")).Header.Get("Content-Encoding"); enc != "gzip" {
		t.Errorf("once they ended, a stream left as %q, want gzip", enc)
	}
}
