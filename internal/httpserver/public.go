package httpserver

import (
	"fmt"
	"net/http"
	"os"
	"path"
	"strings"
)

// confined serves files from one directory through an os.Root, which keeps
// every lookup inside it, symlinks included, and only the files that
// allowed lets through: no PHP source, no hidden file, no directory listing.
type confined struct {
	root  *os.Root
	top   *os.File // the directory itself, open as long as the server: lacks asks it
	files http.Handler
}

func openConfined(dir string) (*confined, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	top, err := root.Open(".")
	if err != nil {
		root.Close()
		return nil, err
	}
	return &confined{root: root, top: top, files: http.FileServerFS(root.FS())}, nil
}

// serve answers r with the file its URL path names and reports true, or
// reports false and leaves w alone when that is no file to serve. With
// index, a directory is served by its index.html, as a web server does.
func (c *confined) serve(w http.ResponseWriter, r *http.Request, index bool) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	name := cleanName(r.URL.Path)
	first, _, _ := strings.Cut(name, "/")
	if name == "" || c.lacks(first) || !allowed(name) {
		return false
	}
	fi, err := c.root.Stat(name)
	if err == nil && fi.IsDir() && index {
		fi, err = c.root.Stat(path.Join(name, "index.html"))
	}
	if err != nil || !fi.Mode().IsRegular() {
		return false
	}
	if !index && strings.HasSuffix(r.URL.Path, "/index.html") {
		return c.page(w, r, name)
	}
	c.files.ServeHTTP(w, r)
	return true
}

// page serves an index.html at its own path. http.FileServer sends that
// path on to the directory's, which only a server of indexes answers.
func (c *confined) page(w http.ResponseWriter, r *http.Request, name string) bool {
	f, err := c.root.Open(name)
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	http.ServeContent(w, r, fi.Name(), fi.ModTime(), f)
	return true
}

// publicFiles serves the regular files under dir at their own paths, as a
// web server's document root does, and hands every other request to next:
// Laravel's public/ next to its routes.
func publicFiles(dir string, next http.Handler) (http.Handler, error) {
	files, err := openConfined(dir)
	if err != nil {
		return nil, fmt.Errorf("public dir: %w", err)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !files.serve(w, r, false) {
			next.ServeHTTP(w, r)
		}
	}), nil
}

// staticFiles is $http->static(): the files under dir at prefix, by the
// rules of publicDir(), and 404 for everything else under prefix.
func staticFiles(prefix, dir string) (http.Handler, error) {
	files, err := openConfined(dir)
	if err != nil {
		return nil, fmt.Errorf("static %s: %w", prefix, err)
	}
	return http.StripPrefix(prefix, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !files.serve(w, r, true) {
			http.NotFound(w, r)
		}
	})), nil
}

// cleanName is the name a URL path has under the root: no "..", no empty
// part, and "" for the root itself. A path that is clean already, as nearly
// every request's is, is not copied.
func cleanName(urlPath string) string {
	if !strings.HasPrefix(urlPath, "/") {
		urlPath = "/" + urlPath
	}
	return path.Clean(urlPath)[1:]
}

// allowed reports whether name, from cleanName, is ever served as a file: no
// PHP source (index.php is the app, not a download) and no hidden file such
// as .env or .git/config. The one hidden directory served is a top-level
// .well-known (RFC 8615: security.txt, ACME challenges, app links).
func allowed(name string) bool {
	if phpSource(path.Base(name)) {
		return false
	}
	for i, part := range strings.Split(name, "/") {
		if strings.HasPrefix(part, ".") && (i > 0 || part != ".well-known") {
			return false
		}
	}
	return true
}

// phpSource reports whether a file's name says it holds PHP code: one of
// PHP's endings (.php, .phtml, .phar, .inc), or .php with more behind it,
// which is what an editor or a deploy leaves of a script (config.php.bak,
// index.php~, page.php5).
func phpSource(base string) bool {
	parts := strings.Split(strings.ToLower(base), ".")
	for i, ext := range parts[1:] {
		last := i == len(parts)-2
		if strings.HasPrefix(ext, "php") || ext == "phtml" || ext == "pht" || ext == "phar" || last && ext == "inc" {
			return true
		}
	}
	return false
}
