package httpserver

import (
	"bufio"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/servertls"
)

func TestToHTTPS(t *testing.T) {
	for _, c := range []struct {
		port, host, target string
		want               string // the Location, "" for 400
	}{
		{"443", "example.com", "/", "https://example.com/"},
		{"443", "example.com:80", "/a/b?x=1&y=%2F", "https://example.com/a/b?x=1&y=%2F"},
		{"8443", "example.com:8080", "/a", "https://example.com:8443/a"},
		{"8443", "example.com", "/a", "https://example.com:8443/a"},
		{"443", "[::1]:80", "/", "https://[::1]/"},
		{"8443", "[::1]", "/", "https://[::1]:8443/"},
		{"443", "example.com", "//evil.test/x", "https://example.com//evil.test/x"},
		{"443", "", "/", ""},
	} {
		req := httptest.NewRequest(http.MethodPost, c.target, nil)
		req.Host = c.host
		rec := httptest.NewRecorder()
		toHTTPS(c.port).ServeHTTP(rec, req)
		if c.want == "" {
			if rec.Code != http.StatusBadRequest {
				t.Errorf("host %q: status %d, want 400", c.host, rec.Code)
			}
			continue
		}
		if got := rec.Header().Get("Location"); rec.Code != http.StatusPermanentRedirect || got != c.want {
			t.Errorf("host %q, %s: %d to %q, want 308 to %q", c.host, c.target, rec.Code, got, c.want)
		}
	}
}

// The listener of redirectHttp() keeps no connection that says nothing: not
// one that has sent no request, and not one that has had its redirect.
func TestRedirectKeepsNoSilentConnection(t *testing.T) {
	defer func(d time.Duration) { redirectTime = d }(redirectTime)
	redirectTime = 200 * time.Millisecond
	r, err := newRedirect("127.0.0.1:0", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 8443}, &servertls.TLS{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.serve() }()
	t.Cleanup(func() { _ = r.srv.Close() })
	addr := r.ln.Addr().String()

	closed := func(conn net.Conn, when string) {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
		if _, err := conn.Read(make([]byte, 1)); err == nil || isTimeout(err) {
			t.Errorf("a connection %s was kept: %v", when, err)
		}
	}
	closed(request(t, addr, ""), "that sent nothing")

	conn := request(t, addr, "GET /a?b=1 HTTP/1.1\r\nHost: example.test\r\n\r\n")
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Location"); resp.StatusCode != http.StatusPermanentRedirect || got != "https://example.test:8443/a?b=1" {
		t.Errorf("status %d to %q", resp.StatusCode, got)
	}
	closed(conn, "that had its redirect")
}
