package phpext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// to sends every request to srv, whatever host it names, as a source host
// would answer it.
type to struct{ srv *httptest.Server }

func (t to) RoundTrip(req *http.Request) (*http.Response, error) {
	u, _ := url.Parse(t.srv.URL)
	r := req.Clone(req.Context())
	r.URL.Scheme, r.URL.Host = u.Scheme, u.Host
	return http.DefaultTransport.RoundTrip(r)
}

func TestFetch(t *testing.T) {
	body := "the archive"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/get/apcu-5.1.28.tgz":
			w.Write([]byte(body))
		case "/away":
			http.Redirect(w, r, "https://evil.example/x", http.StatusFound)
		case "/big":
			w.Write(make([]byte, 1024))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	client := Client()
	client.Transport = to{srv}
	dir := t.TempDir()
	sum, err := Fetch(context.Background(), client, PECLURL("apcu-5.1.28"), filepath.Join(dir, "a"))
	want := sha256.Sum256([]byte(body))
	if err != nil || sum != hex.EncodeToString(want[:]) {
		t.Fatalf("%s, %v", sum, err)
	}
	if _, err := Fetch(context.Background(), client, "https://pecl.php.net/away", filepath.Join(dir, "b")); err == nil || !strings.Contains(err.Error(), "evil.example") {
		t.Errorf("a redirect to another host: %v", err)
	}
	if _, err := Fetch(context.Background(), client, "https://pecl.php.net/missing", filepath.Join(dir, "c")); err == nil {
		t.Error("a 404 was taken")
	}
	if _, err := Fetch(context.Background(), client, "http://pecl.php.net/get/apcu-5.1.28.tgz", filepath.Join(dir, "d")); err == nil {
		t.Error("http was taken")
	}
	if _, err := Fetch(context.Background(), client, PECLURL("apcu-5.1.28"), filepath.Join(dir, "a")); err == nil {
		t.Error("a file that is there was written over")
	}
}

// A failure that may pass is tried again, and one that cannot is not.
func TestFetchTriesAgain(t *testing.T) {
	retryPause = time.Millisecond
	t.Cleanup(func() { retryPause = 2 * time.Second })
	body := "the archive"
	var mu sync.Mutex
	tries := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		tries[r.URL.Path]++
		n := tries[r.URL.Path]
		mu.Unlock()
		switch {
		case r.URL.Path == "/busy" && n < 3:
			http.Error(w, "busy", http.StatusServiceUnavailable)
		case r.URL.Path == "/cut" && n == 1:
			// Less than the length it names: the client's read fails.
			w.Header().Set("Content-Length", "100")
			w.Write([]byte("part"))
		case r.URL.Path == "/down":
			http.Error(w, "down", http.StatusInternalServerError)
		case r.URL.Path == "/missing":
			http.NotFound(w, r)
		case r.URL.Path == "/away":
			http.Redirect(w, r, "https://evil.example/x", http.StatusFound)
		default:
			w.Write([]byte(body))
		}
	}))
	defer srv.Close()
	client := Client()
	client.Transport = to{srv}
	dir := t.TempDir()
	want := sha256.Sum256([]byte(body))
	for _, path := range []string{"/busy", "/cut"} {
		file := filepath.Join(dir, path[1:])
		sum, err := Fetch(context.Background(), client, "https://pecl.php.net"+path, file)
		got, _ := os.ReadFile(file)
		if err != nil || sum != hex.EncodeToString(want[:]) || string(got) != body {
			t.Errorf("%s: %q, %s, %v", path, got, sum, err)
		}
	}
	for _, path := range []string{"/down", "/missing", "/away"} {
		if _, err := Fetch(context.Background(), client, "https://pecl.php.net"+path, filepath.Join(dir, path[1:])); err == nil {
			t.Errorf("%s was taken", path)
		}
	}
	mu.Lock()
	wantTries := map[string]int{"/busy": 3, "/cut": 2, "/down": retries + 1, "/missing": 1, "/away": 1}
	for path, n := range wantTries {
		if tries[path] != n {
			t.Errorf("%s was tried %d times, not %d", path, tries[path], n)
		}
	}
	mu.Unlock()

	retryPause = time.Hour
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	if _, err := Fetch(ctx, client, "https://pecl.php.net/down", filepath.Join(dir, "late")); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("a context that ends during the pause: %v", err)
	}
	if d := time.Since(start); d > 10*time.Second {
		t.Errorf("the pause outlived its context: %s", d)
	}
}
