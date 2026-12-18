package test

import (
	"bufio"
	"bytes"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/klauspost/compress/gzip"
	"github.com/klauspost/compress/zstd"
)

// asSent is a client that leaves a body as the server encoded it.
var asSent = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableCompression: true}}

// startCompress serves examples/compress (its server.php, or with args
// another path) on one PHP thread and returns its base URL.
func startCompress(t *testing.T, args ...string) string {
	t.Helper()
	addr := freeAddr()
	if len(args) == 0 {
		args = []string{"../examples/compress/server.php", "--threads", "1"}
	} else {
		args = append(args, "--listen", addr)
	}
	logs := &syncBuffer{}
	cmd := exec.Command(cairoBin, append([]string{"serve"}, args...)...)
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr)
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		asSent.CloseIdleConnections()
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("server log:\n%s", logs.String())
		}
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return "http://" + addr
}

// decoded reads what the encoding named name wrote.
func decoded(t *testing.T, name string, r io.Reader) io.Reader {
	t.Helper()
	switch name {
	case "zstd":
		d, err := zstd.NewReader(r)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(d.Close)
		return d
	case "br":
		return brotli.NewReader(r)
	case "gzip":
		d, err := gzip.NewReader(r)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	return r
}

// encoded is a GET with the Accept-Encoding accept: the answer, the bytes
// that came and the body they are.
func encoded(t *testing.T, url, accept string, header ...string) (res *http.Response, sent int, body string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	if accept != "" {
		req.Header.Set("Accept-Encoding", accept)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := asSent.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	b, err := io.ReadAll(decoded(t, res.Header.Get("Content-Encoding"), bytes.NewReader(raw)))
	if err != nil {
		t.Fatalf("GET %s: its %s body: %v", url, res.Header.Get("Content-Encoding"), err)
	}
	return res, len(raw), string(b)
}

func TestAnswersAreCompressed(t *testing.T) {
	base := startCompress(t)
	browser := "gzip, deflate, br, zstd"
	for _, tc := range []struct{ path, accept, want string }{
		{"/page", "zstd", "zstd"},
		{"/page", "gzip", "gzip"},
		{"/page", browser, "zstd"},
		{"/page", "gzip, deflate, br", "gzip"}, // a browser without zstd: Brotli is for what is kept
		{"/page", "br", ""},
		{"/page", "identity", ""},
		{"/api", browser, "zstd"},
		{"/report", browser, "zstd"},
		{"/report", "gzip", "gzip"},
		{"/report?pages=400", browser, "zstd"}, // 5.6 MB: compressed as it is written
		{"/report?pages=400", "gzip", "gzip"},
		{"/assets/app.css", browser, "zstd"},
		{"/kept", browser, "br"},
		{"/kept", "gzip, zstd", "zstd"},
		{"/kept", "gzip", "gzip"},
		{"/short", browser, ""},
		{"/image", browser, ""},
		{"/account?q=x", browser, ""},
		{"/events", browser, ""},
	} {
		plain, size, want := encoded(t, base+tc.path, "")
		res, sent, body := encoded(t, base+tc.path, tc.accept)
		if got := res.Header.Get("Content-Encoding"); got != tc.want || plain.Header.Get("Content-Encoding") != "" {
			t.Errorf("%s for %q: Content-Encoding %q, want %q", tc.path, tc.accept, got, tc.want)
			continue
		}
		if tc.path != "/account?q=x" && body != want { // a new secret each time
			t.Errorf("%s for %q: the body is not the one that leaves as it is", tc.path, tc.accept)
		}
		if tc.want != "" && (sent*2 > size || !strings.Contains(res.Header.Get("Vary"), "Accept-Encoding") || !strings.Contains(plain.Header.Get("Vary"), "Accept-Encoding")) {
			t.Errorf("%s for %q: %d bytes of %d, Vary %q and %q", tc.path, tc.accept, sent, size, res.Header.Get("Vary"), plain.Header.Get("Vary"))
		}
		if tc.want == "" && sent != size {
			t.Errorf("%s for %q: %d bytes of %d", tc.path, tc.accept, sent, size)
		}
	}
}

// PHP makes the ETag of the page and compares what comes back with it: the
// encoding's name, which Go added on the way out, is off on the way in.
func TestCompressedAnswerIsNotModified(t *testing.T) {
	base := startCompress(t)
	first, _, _ := encoded(t, base+"/page", "zstd")
	etag := first.Header.Get("ETag")
	if !strings.HasSuffix(etag, `-zstd"`) {
		t.Fatalf("ETag %s", etag)
	}
	res, sent, _ := encoded(t, base+"/page", "zstd", "If-None-Match", etag)
	if res.StatusCode != http.StatusNotModified || sent != 0 || !strings.Contains(res.Header.Get("Vary"), "Accept-Encoding") {
		t.Errorf("%d with %d bytes, head %v", res.StatusCode, sent, res.Header)
	}
	req, _ := http.NewRequest("HEAD", base+"/page", nil)
	req.Header.Set("Accept-Encoding", "zstd")
	head, err := asSent.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	head.Body.Close()
	if head.Header.Get("Content-Encoding") != "zstd" || head.Header.Get("ETag") != etag {
		t.Errorf("HEAD: head %v", head.Header)
	}
}

// Go compresses, so a PHP thread is held by none of it: fifty requests that
// each wait a second are answered compressed in about a second by one
// thread, and a stream's first piece is read while its handler waits.
func TestCompressionHoldsNoThread(t *testing.T) {
	base := startCompress(t)
	_, _, want := encoded(t, base+"/page", "")
	const n = 50
	var wg sync.WaitGroup
	start := time.Now()
	for i := range n {
		wg.Go(func() {
			accept := []string{"zstd", "gzip"}[i%2]
			res, _, body := encoded(t, base+"/slow?wait=1", accept)
			if res.Header.Get("Content-Encoding") != accept || body != want {
				t.Errorf("Content-Encoding %q for %q, %d bytes", res.Header.Get("Content-Encoding"), accept, len(body))
			}
		})
	}
	wg.Wait()
	if took := time.Since(start); took > 2500*time.Millisecond {
		t.Errorf("%d compressed requests that each wait 1s took %v on one PHP thread", n, took)
	}

	for _, accept := range []string{"zstd", "gzip"} {
		req, _ := http.NewRequest("GET", base+"/stream?wait=0.5", nil)
		req.Header.Set("Accept-Encoding", accept)
		start = time.Now()
		res, err := asSent.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.Header.Get("Content-Encoding") != accept {
			t.Errorf("a stream for %q: Content-Encoding %q", accept, res.Header.Get("Content-Encoding"))
		}
		r := bufio.NewReader(decoded(t, accept, res.Body))
		first, _ := r.ReadString('\n')
		early := time.Since(start)
		rest, err := io.ReadAll(r)
		res.Body.Close()
		if first != "{\"piece\":1}\n" || string(rest) != "{\"piece\":2}\n" || err != nil {
			t.Fatalf("%s stream: %q then %q (%v)", accept, first, rest, err)
		}
		if early > 400*time.Millisecond || time.Since(start) < 500*time.Millisecond {
			t.Errorf("%s stream: the first piece came after %v and the last after %v: not while the handler waited", accept, early, time.Since(start))
		}
	}
}

// A folder served with no declaration has the flag instead of the call.
func TestPlainScriptsAreCompressed(t *testing.T) {
	base := startCompress(t, "../examples/compress/plain", "--compress")
	_, size, want := encoded(t, base+"/", "")
	res, sent, body := encoded(t, base+"/", "gzip, deflate, br, zstd")
	if res.Header.Get("Content-Encoding") != "zstd" || body != want || sent*2 > size {
		t.Errorf("Content-Encoding %q, %d bytes of %d", res.Header.Get("Content-Encoding"), sent, size)
	}

	out, err := exec.Command(cairoBin, "serve", "../examples/compress/server.php", "--compress").CombinedOutput()
	if err == nil || !strings.Contains(string(out), "--compress") {
		t.Errorf("a declaration served with --compress: %v\n%s", err, out)
	}
}

// compress(skipPrivate: true): a private answer to a request with a cookie
// leaves as it is; to one without, it is compressed.
func TestCompressSkipsAPrivateAnswerToACookie(t *testing.T) {
	base := startCompress(t)
	for _, tc := range []struct {
		cookie string
		want   string
	}{{"session=1", ""}, {"", "zstd"}} {
		req, _ := http.NewRequest("GET", base+"/me", nil)
		req.Header.Set("Accept-Encoding", "zstd")
		if tc.cookie != "" {
			req.Header.Set("Cookie", tc.cookie)
		}
		res, err := asSent.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if got := res.Header.Get("Content-Encoding"); got != tc.want {
			t.Errorf("cookie %q: Content-Encoding %q, want %q", tc.cookie, got, tc.want)
		}
	}
}
