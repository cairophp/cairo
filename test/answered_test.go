package test

import (
	"bufio"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// The access log and the metrics tell of every request what it was answered
// with: the status after the hints, and the one that went out before a
// stream broke off.
func TestLogAndMetricsTellTheAnswersStatus(t *testing.T) {
	s := serveOnOneThread(t, "testdata/answered/server.php")
	for path, status := range map[string]int{"/hints": http.StatusTeapot, "/fails": http.StatusAccepted} {
		resp, err := http.Get("http://" + s.addr + path)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != status {
			t.Errorf("%s answered %d, want %d", path, resp.StatusCode, status)
		}
	}
	for _, line := range []string{"path=/hints status=418 ", "path=/fails status=202 "} {
		if got := s.lines(line, 1); got != 1 {
			t.Errorf("the access log has %d lines with %q\n%s", got, line, s.logs.String())
		}
	}
	metrics, err := s.fetch("/metrics")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`route="/hints",status="418"} 1`, `route="/fails",status="202"} 1`} {
		if !strings.Contains(metrics, `cairo_http_request_duration_seconds_count{method="GET",`+want) {
			t.Errorf("the metrics have no %s", want)
		}
	}
}

// A client that is slow to read the answer of a streamBody() route has the
// connection for its next request as it was: that one was answered with an
// empty 200, because its context had ended before it began.
func TestRequestAfterAStreamBodyRoute(t *testing.T) {
	s := serveOnOneThread(t, "testdata/answered/server.php")
	conn, err := net.Dial("tcp", s.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	answers := bufio.NewReader(conn)
	ask := func(path string, slow time.Duration) string {
		t.Helper()
		if _, err := io.WriteString(conn, "GET "+path+" HTTP/1.1\r\nHost: x\r\n\r\n"); err != nil {
			t.Fatal(err)
		}
		time.Sleep(slow)
		resp, err := http.ReadResponse(answers, nil)
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return string(body)
	}
	// The server gives what is left of a body a second to arrive.
	if got := ask("/large", 1300*time.Millisecond); len(got) != 16<<20 {
		t.Fatalf("/large has %d bytes", len(got))
	}
	if got := ask("/wait", 0); got != "waited" {
		t.Errorf("the next request was answered %q", got)
	}
}
