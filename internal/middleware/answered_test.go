package middleware

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Whoever tells of requests hears of each once, with the status that it
// was answered with: not of a hint before the answer, and also of an answer
// that broke off.
func TestStatusOfAnAnswer(t *testing.T) {
	for name, c := range map[string]struct {
		h      http.HandlerFunc
		status int
		ended  any
	}{
		"nothing written": {func(http.ResponseWriter, *http.Request) {}, 200, nil},
		"a body alone":    {func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "x") }, 200, nil},
		"a status":        {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(404); w.WriteHeader(500) }, 404, nil},
		"early hints": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusEarlyHints)
			w.WriteHeader(http.StatusTeapot)
		}, 418, nil},
		"another protocol": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusSwitchingProtocols) }, 101, nil},
		"broken off": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, "half")
			panic(http.ErrAbortHandler)
		}, 200, http.ErrAbortHandler},
		"nobody to answer": {func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }, 499, http.ErrAbortHandler},
		"a bug":            {func(http.ResponseWriter, *http.Request) { panic("a bug") }, 500, "a bug"},
	} {
		t.Run(name, func(t *testing.T) {
			var told []int
			var ended any
			func() {
				defer func() { ended = recover() }()
				a := &Answered{ResponseWriter: httptest.NewRecorder()}
				a.Serve(c.h, httptest.NewRequest("GET", "/", nil), func(status int) { told = append(told, status) })
			}()
			if len(told) != 1 || told[0] != c.status || ended != c.ended {
				t.Errorf("told of %v and ended with %v, want %d and %v", told, ended, c.status, c.ended)
			}
		})
	}
}

// fileSender is a ResponseWriter that can send a file by itself, as the
// server's can.
type fileSender struct {
	*httptest.ResponseRecorder
	sent int64
}

func (f *fileSender) ReadFrom(r io.Reader) (n int64, err error) {
	n, err = io.Copy(f.ResponseRecorder, r)
	f.sent += n
	return n, err
}

// A file that is served under the access log still goes the server's own
// way, and its bytes are in the line.
func TestAccessLogLeavesFilesToTheServer(t *testing.T) {
	var lines bytes.Buffer
	h := accessLog(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.CopyN(w, strings.NewReader("a file of some bytes"), 6)
	}), slog.New(slog.NewTextHandler(&lines, nil)))
	w := &fileSender{ResponseRecorder: httptest.NewRecorder()}
	h.ServeHTTP(w, httptest.NewRequest("GET", "/file", nil))
	if w.sent != 6 || w.Body.String() != "a file" {
		t.Errorf("%d bytes went the server's way, of %q", w.sent, w.Body)
	}
	if !strings.Contains(lines.String(), "status=200 bytes=6 ") {
		t.Errorf("the line is %s", &lines)
	}
}
