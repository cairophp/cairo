package test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// installFrameworks has Composer install the packages of dir, unless they are
// there. An install that failed can leave an autoload.php beside packages that
// are not there (a download that was cut off), so only Composer's word counts:
// what a failed one left goes, and the next test that needs the packages asks
// again. The suite runs in several processes at once (parts_test.go), so the
// directory is locked meanwhile: two installs at once delete each other's
// files.
func installFrameworks(t *testing.T, dir string) error {
	t.Helper()
	lock, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer lock.Close() // which unlocks it
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	vendor := filepath.Join(dir, "vendor")
	if _, err := os.Stat(filepath.Join(vendor, "autoload.php")); err == nil {
		return nil
	}
	if _, err := exec.LookPath("composer"); err != nil {
		return errors.New("composer is not installed")
	}
	for _, args := range [][]string{
		{"install", "--no-interaction", "--no-progress"},
		{"install", "--no-interaction", "--no-progress", "--prefer-source"}, // no dist downloads
	} {
		cmd := exec.Command("composer", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err == nil {
			return nil
		}
		t.Logf("composer %v: %v\n%s", args, err, out)
		if err := os.RemoveAll(vendor); err != nil {
			return err
		}
	}
	return errors.New("composer install failed (see above)")
}

// Tests that need the packages at the same time have them installed once.
func TestFrameworksAreInstalledOnce(t *testing.T) {
	bin, dir := t.TempDir(), t.TempDir()
	script := "#!/bin/sh\necho run >> runs\nmkdir vendor || exit 1\nsleep 0.2\necho > vendor/autoload.php\n"
	if err := os.WriteFile(filepath.Join(bin, "composer"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	var installs sync.WaitGroup
	for range 4 {
		installs.Go(func() {
			if err := installFrameworks(t, dir); err != nil {
				t.Error(err)
			}
		})
	}
	installs.Wait()
	if runs, err := os.ReadFile(filepath.Join(dir, "runs")); err != nil || string(runs) != "run\n" {
		t.Errorf("composer ran %q (%v), want once", runs, err)
	}
}

// startFrameworks runs examples/frameworks, installing its Composer packages
// first, in fiber mode or with CAIRO_CONCURRENCY=isolated, with env added. It
// skips when Composer is not available.
func startFrameworks(t *testing.T, mode string, env ...string) string {
	t.Helper()
	dir := "../examples/frameworks"
	if err := installFrameworks(t, dir); err != nil {
		t.Skip(err)
	}
	addr := freeAddr()
	cmd := exec.Command(cairoBin, commandLine(dir+"/server.php", "--threads", "1", "--offload-threads", "1")...)
	cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_CONCURRENCY="+mode), env...)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return "http://" + addr
}

// portOf is the port of a server's base URL.
func portOf(t *testing.T, base string) int {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// An app that gave Symfony a request factory (Request::setFactory()) gets its
// own request class, as from createFromGlobals() under PHP-FPM.
func TestSymfonyRequestFactory(t *testing.T) {
	base := startFrameworks(t, "fibers", "CAIRO_TEST_REQUEST_FACTORY=1")
	req, _ := http.NewRequest("POST", base+"/sf/7?a[]=1&a[]=2", strings.NewReader("title=report"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept-Language", "ar")
	out, _ := doJSON(t, req, 202)
	for key, want := range map[string]any{
		"class": "AppRequest", "uri": "/sf/7?a[]=1&a[]=2", "language": "ar",
		"query": map[string]any{"a": []any{"1", "2"}}, "post": map[string]any{"title": "report"}, "id": "7",
	} {
		if !reflect.DeepEqual(out[key], want) {
			t.Errorf("%s = %v, want %v", key, out[key], want)
		}
	}
}

func doJSON(t *testing.T, req *http.Request, wantStatus int) (map[string]any, http.Header) {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != wantStatus {
		t.Fatalf("%s %s: status %d, want %d: %s", req.Method, req.URL, resp.StatusCode, wantStatus, raw)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return out, resp.Header
}

func TestPSR15Handler(t *testing.T) {
	base := startFrameworks(t, "fibers")

	// A route with a parameter, a multipart body with a nested file field.
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("name", "Mohamed")
	_ = mw.WriteField("tags[]", "a")
	fw, _ := mw.CreateFormFile("docs[]", "one.txt")
	_, _ = fw.Write([]byte("first"))
	_ = mw.Close()
	req, _ := http.NewRequest("POST", base+"/psr/42?x=1&y[]=2", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Test", "hello")
	req.AddCookie(&http.Cookie{Name: "session", Value: "abc"})
	out, hdr := doJSON(t, req, 201)
	if got := hdr.Values("X-Handler"); !reflect.DeepEqual(got, []string{"psr15", "echo"}) {
		t.Errorf("X-Handler = %v", got)
	}
	checks := map[string]any{
		"kind":       "psr15",
		"method":     "POST",
		"protocol":   "1.1",
		"header":     "hello",
		"query":      map[string]any{"x": "1", "y": []any{"2"}},
		"cookies":    map[string]any{"session": "abc"},
		"parsed":     map[string]any{"name": "Mohamed", "tags": []any{"a"}},
		"files":      map[string]any{"docs": []any{map[string]any{"name": "one.txt", "size": float64(5), "body": "first"}}},
		"attributes": map[string]any{"id": "42"},
		"context":    true,
		"remote":     "127.0.0.1",
	}
	for k, want := range checks {
		if !reflect.DeepEqual(out[k], want) {
			t.Errorf("%s = %#v, want %#v", k, out[k], want)
		}
	}
	if uri, _ := out["uri"].(string); !strings.HasSuffix(uri, "/psr/42?x=1&y%5B%5D=2") || !strings.HasPrefix(uri, "http://127.0.0.1:") {
		t.Errorf("uri = %q", uri)
	}

	// The fallback: any method, any path no route matches.
	req, _ = http.NewRequest("DELETE", base+"/anything/else", strings.NewReader(`{"a":1}`))
	out, _ = doJSON(t, req, 201)
	if out["method"] != "DELETE" || out["body"] != `{"a":1}` || out["parsed"] != nil {
		t.Errorf("fallback: %v", out)
	}
	// Routes still win over the fallback.
	resp, err := http.Get(base + "/cairo")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "cairo route" {
		t.Errorf("/cairo = %q", b)
	}
}

func TestSymfonyKernel(t *testing.T) {
	for _, mode := range []string{"fibers", "isolated"} {
		t.Run(mode, func(t *testing.T) { testSymfonyKernel(t, startFrameworks(t, mode), mode) })
	}
}

func testSymfonyKernel(t *testing.T, base, mode string) {
	if resp, err := http.Get(base + "/missing-extensions"); err == nil {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(b) != "[]" {
			t.Skipf("this PHP build lacks extensions symfony/http-foundation needs: %s", b)
		}
	}

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("title", "report")
	fw, _ := mw.CreateFormFile("doc", "r.txt")
	_, _ = fw.Write([]byte("contents"))
	_ = mw.Close()
	req, _ := http.NewRequest("POST", base+"/sf/7?page=2", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.Header.Set("X-Test", "sf")
	req.AddCookie(&http.Cookie{Name: "session", Value: "xyz"})
	out, hdr := doJSON(t, req, 202)
	want := map[string]any{
		"kind": "symfony", "method": "POST", "path": "/sf/7",
		"query": map[string]any{"page": "2"}, "post": map[string]any{"title": "report"}, "json": nil,
		"cookie": "xyz", "header": "sf", "file": []any{"r.txt", true, "contents"}, "id": "7",
		"secure": false, "client_ip": "127.0.0.1",
		// The request is the client's own: the host and port it named, the query as it wrote it,
		// and no Accept-Language where it sent none.
		"http_host": strings.TrimPrefix(base, "http://"), "port": float64(portOf(t, base)), "uri": "/sf/7?page=2",
		"server_port": strconv.Itoa(portOf(t, base)),
		"language":    nil, "class": "Symfony\\Component\\HttpFoundation\\Request",
	}
	if !reflect.DeepEqual(out, want) {
		t.Errorf("symfony request:\n got  %v\n want %v", out, want)
	}
	if c := hdr.Get("Set-Cookie"); !strings.HasPrefix(c, "seen=yes") {
		t.Errorf("Set-Cookie = %q", c)
	}

	req, _ = http.NewRequest("POST", base+"/sf/8", strings.NewReader(`{"n":3}`))
	req.Header.Set("Content-Type", "application/json")
	out, _ = doJSON(t, req, 202)
	if !reflect.DeepEqual(out["json"], map[string]any{"n": float64(3)}) {
		t.Errorf("json body: %v", out["json"])
	}

	resp, err := http.Get(base + "/sf/stream")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "part 1\npart 2\n" {
		t.Errorf("streamed response = %q", b)
	}

	// Isolated mode fills the superglobals; the Symfony request is made from
	// that same build, not from a second one.
	if mode == "isolated" {
		req, _ = http.NewRequest("GET", base+"/sf/once", nil)
		if out, _ := doJSON(t, req, 200); out["same"] != true {
			t.Errorf("/sf/once = %v: the request and $_SERVER were built apart", out)
		}
	}

	// terminate() ran after each response.
	resp, err = http.Get(base + "/sf/terminated")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	var terminated []string
	_ = json.Unmarshal(b, &terminated)
	ran := []string{"/sf/7", "/sf/8", "/sf/stream"}
	if mode == "isolated" {
		ran = append(ran, "/sf/once")
	}
	if !reflect.DeepEqual(terminated, ran) {
		t.Errorf("terminated = %s", b)
	}
	// SERVER_PORT is the listener's, as a web server sets it: a client that
	// names another port in its Host does not choose it.
	req, _ = http.NewRequest("GET", base+"/sf/9", nil)
	req.Host = "example.com:8081"
	if out, _ := doJSON(t, req, 202); out["server_port"] != strconv.Itoa(portOf(t, base)) {
		t.Errorf("SERVER_PORT %v with Host example.com:8081, want the server's %d", out["server_port"], portOf(t, base))
	}
}
