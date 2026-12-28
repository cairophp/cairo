package httpserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
)

func TestPublicFiles(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("robots.txt", "robots")
	write("build/app.css", "css")
	write("docs/index.html", "a page")
	write("index.php", "<?php source")
	write("upload.PHP", "<?php source")
	for _, name := range []string{"config.php.bak", "index.php~", "old.php5", "view.phtml", "db.inc", "tool.phar", "page.PHP.orig", "lib/x.php.save"} {
		write(name, "<?php source")
	}
	write("jquery.inc.js", "js")
	write("php.txt", "about php")
	write(".env", "SECRET=1")
	write(".well-known/x", "well-known")
	write("css/.well-known/x", "hidden dir")
	if err := os.WriteFile(filepath.Join(outside, "secret"), []byte("outside"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "secret"), filepath.Join(dir, "link")); err != nil {
		t.Fatal(err)
	}

	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "app "+r.URL.Path)
	})
	h, err := publicFiles(dir, app)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ method, path, want string }{
		{"GET", "/robots.txt", "robots"},
		{"GET", "/build/app.css", "css"},
		{"HEAD", "/robots.txt", ""},
		{"POST", "/robots.txt", "app /robots.txt"},
		{"GET", "/", "app /"},
		{"GET", "/build", "app /build"},
		{"GET", "/docs/index.html", "a page"}, // http.FileServer sends this on to /docs/
		{"GET", "/docs/", "app /docs/"},
		{"GET", "/missing.css", "app /missing.css"},
		{"GET", "/index.php", "app /index.php"},
		{"GET", "/upload.PHP", "app /upload.PHP"},
		{"GET", "/config.php.bak", "app /config.php.bak"},
		{"GET", "/index.php~", "app /index.php~"},
		{"GET", "/old.php5", "app /old.php5"},
		{"GET", "/view.phtml", "app /view.phtml"},
		{"GET", "/db.inc", "app /db.inc"},
		{"GET", "/tool.phar", "app /tool.phar"},
		{"GET", "/page.PHP.orig", "app /page.PHP.orig"},
		{"GET", "/lib/x.php.save", "app /lib/x.php.save"},
		{"GET", "/jquery.inc.js", "js"},
		{"GET", "/php.txt", "about php"},
		{"GET", "/.env", "app /.env"},
		{"GET", "/.well-known/x", "well-known"},
		{"GET", "/css/.well-known/x", "app /css/.well-known/x"},
		{"GET", "/link", "app /link"},
		{"GET", "/../" + filepath.Base(outside) + "/secret", "app /../" + filepath.Base(outside) + "/secret"},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(c.method, "http://x"+c.path, nil)
		h.ServeHTTP(rec, req)
		if got := rec.Body.String(); got != c.want {
			t.Errorf("%s %s: got %q, want %q", c.method, c.path, got, c.want)
		}
	}
}

// Nothing of the directory is remembered: a file is served from the moment
// it is there and not after it is gone, and a first part that the kernel
// cannot say is missing (too long, a zero byte, a file where a directory is
// asked for) is no file to serve.
func TestPublicFilesSeeTheDirectoryAsItIs(t *testing.T) {
	dir := t.TempDir()
	app := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "app")
	})
	h, err := publicFiles(dir, app)
	if err != nil {
		t.Fatal(err)
	}
	get := func(target string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "http://x"+target, nil))
		return rec.Body.String()
	}
	for _, target := range []string{"/new.txt", "/build/app.js"} {
		if got := get(target); got != "app" {
			t.Fatalf("%s before it is there: %q", target, got)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "new.txt"), []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "build"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "build", "app.js"), []byte("js"), 0o644); err != nil {
		t.Fatal(err)
	}
	for target, want := range map[string]string{
		"/new.txt":                           "new",
		"/build/app.js":                      "js",
		"/new.txt/more":                      "app",
		"/new.txt%00":                        "app",
		"/%00":                               "app",
		"/" + strings.Repeat("a", 300):       "app",
		"/build/" + strings.Repeat("a", 300): "app",
	} {
		if got := get(target); got != want {
			t.Errorf("%.20s: got %q, want %q", target, got, want)
		}
	}
	if err := os.Remove(filepath.Join(dir, "new.txt")); err != nil {
		t.Fatal(err)
	}
	if got := get("/new.txt"); got != "app" {
		t.Errorf("/new.txt after it is gone: %q", got)
	}
}

// cleanName names what path.Clean names, with and without the slash that
// StripPrefix takes off.
func TestCleanName(t *testing.T) {
	for _, p := range []string{"", "/", "/a", "a", "/a/b", "a/b", "/a/", "//a", "/a//b/./c/..", "/../x", "/..", "../../x", "/a/../../b", "/.", "/./", "/a/b/../../.."} {
		want := strings.TrimPrefix(path.Clean("/"+p), "/")
		if got := cleanName(p); got != want {
			t.Errorf("%q: got %q, want %q", p, got, want)
		}
	}
}

// What a publicDir() costs a request that is a route's: the question, and
// then the app.
func BenchmarkPublicMiss(b *testing.B) {
	dir := b.TempDir()
	for _, name := range []string{"index.php", "favicon.ico", "robots.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("x"), 0o644); err != nil {
			b.Fatal(err)
		}
	}
	h, err := publicFiles(dir, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	if err != nil {
		b.Fatal(err)
	}
	for _, target := range []string{"/hello", "/api/items/42"} {
		b.Run(target, func(b *testing.B) {
			req := httptest.NewRequest("GET", target, nil)
			b.ReportAllocs()
			for b.Loop() {
				h.ServeHTTP(nil, req)
			}
		})
	}
}
