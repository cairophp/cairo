package phpext

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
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
