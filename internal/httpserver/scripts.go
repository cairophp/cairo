package httpserver

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// scripts maps a request to a PHP script under a directory, as a web server
// in front of PHP-FPM does (nginx's try_files with fastcgi_split_path_info):
// $http->scripts(), for apps that are a set of scripts. Go serves the other
// files of the directory (publicFiles); this only names the script, and
// PHP runs it in a PHP request of its own (classic mode).
type scripts struct {
	root  *os.Root
	dir   string // absolute, the directory PHP opens the scripts in
	front string // the front controller, a .php file of dir by its name
}

// script is what PHP gets of the script that answers a request.
type script struct {
	file     string // the absolute path PHP runs
	name     string // its URL path, SCRIPT_NAME
	pathInfo string // what follows it in the request's path, PATH_INFO
	port     string // the port the request came in on, SERVER_PORT
	dir      string // DOCUMENT_ROOT
}

type scriptKey struct{}

func openScripts(dir, front string) (*scripts, error) {
	if front == "" {
		front = "index.php"
	}
	if front != filepath.Base(front) || !strings.EqualFold(filepath.Ext(front), ".php") || strings.HasPrefix(front, ".") {
		return nil, fmt.Errorf("scripts: the front controller %q is not a .php file of the directory", front)
	}
	abs, err := filepath.Abs(dir)
	if err == nil {
		abs, err = filepath.EvalSymlinks(abs)
	}
	if err != nil {
		return nil, fmt.Errorf("scripts: %w", err)
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf("scripts: %w", err)
	}
	return &scripts{root: root, dir: abs, front: front}, nil
}

// handler passes on, with its script, each request that has one, and
// answers the others itself: 404, or a redirect from a directory to its
// path with a slash, whose index.php then answers.
func (s *scripts) handler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		sc, dir := s.find(req.URL.Path)
		switch {
		case dir != "":
			// To the directory that was found, not to the path as it came:
			// that one may spell another host ("//host/..").
			u := url.URL{Path: "/" + dir + "/", RawQuery: req.URL.RawQuery}
			http.Redirect(w, req, u.String(), http.StatusMovedPermanently)
		case sc == nil:
			http.NotFound(w, req)
		default:
			if addr, ok := req.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
				_, sc.port, _ = net.SplitHostPort(addr.String())
			}
			next.ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), scriptKey{}, sc)))
		}
	})
}

// find names the script of a URL path: the first part of the path that is
// a .php file, with the rest as its PATH_INFO; else the index.php of the
// directory the path names; else the root's front controller (index.php
// by default: WordPress' pretty links). A directory named without its
// slash is to be redirected to it, and is returned by its name. Hidden
// parts (.git, .env) are never a file here, and os.Root keeps every lookup
// inside the directory, symlinks included.
func (s *scripts) find(urlPath string) (sc *script, dir string) {
	name := strings.TrimPrefix(path.Clean("/"+urlPath), "/")
	// Each part by where it ends in name, so that a path of many parts is
	// read once, and the disk is asked once for each part that ends in
	// .php, as deep as the directories really go.
	for start := 0; start < len(name); {
		end := len(name)
		if i := strings.IndexByte(name[start:], '/'); i >= 0 {
			end = start + i
		}
		part := name[start:end]
		if strings.HasPrefix(part, ".") {
			return s.frontScript(), ""
		}
		if strings.EqualFold(path.Ext(part), ".php") {
			fi, err := s.root.Stat(name[:end])
			if err == nil && fi.Mode().IsRegular() {
				pathInfo := name[end:]
				if strings.HasSuffix(urlPath, "/") {
					pathInfo += "/" // path.Clean took it, and it is the client's
				}
				return s.at(name[:end], pathInfo), ""
			}
			if err != nil || !fi.IsDir() {
				break // nothing is below what is no directory
			}
		}
		start = end + 1
	}
	if fi, err := s.root.Stat(dirName(name)); err == nil && fi.IsDir() && s.isFile(path.Join(name, "index.php")) {
		if name != "" && !strings.HasSuffix(urlPath, "/") {
			return nil, name
		}
		return s.at(path.Join(name, "index.php"), ""), ""
	}
	return s.frontScript(), ""
}

// dirName is how os.Root names the directory of a cleaned URL path.
func dirName(name string) string {
	if name == "" {
		return "."
	}
	return name
}

func (s *scripts) frontScript() *script {
	if !s.isFile(s.front) {
		return nil
	}
	return s.at(s.front, "")
}

func (s *scripts) isFile(name string) bool {
	fi, err := s.root.Stat(name)
	return err == nil && fi.Mode().IsRegular()
}

func (s *scripts) at(name, pathInfo string) *script {
	return &script{file: filepath.Join(s.dir, filepath.FromSlash(name)), name: "/" + name, pathInfo: pathInfo, dir: s.dir}
}
