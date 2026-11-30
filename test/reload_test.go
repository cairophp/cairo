package test

import (
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// reloadApp is examples/reload, served from a copy that a test can change.
type reloadApp struct {
	t      *testing.T
	dir    string // where the copy is
	addr   string
	cmd    *exec.Cmd
	logs   syncBuffer
	client *http.Client
}

// copyReload copies examples/reload to dir.
func copyReload(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"server.php", "greeting.php"} {
		code, err := os.ReadFile(filepath.Join("../examples/reload", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), code, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// startReload serves a copy of examples/reload.
func startReload(t *testing.T, args ...string) *reloadApp {
	t.Helper()
	dir := t.TempDir()
	copyReload(t, dir)
	return serveReload(t, dir, nil, args...)
}

// serveReload serves the copy of examples/reload in dir, which may be a
// link to it.
func serveReload(t *testing.T, dir string, env []string, args ...string) *reloadApp {
	t.Helper()
	app := &reloadApp{t: t, dir: dir, addr: freeAddr(), client: &http.Client{Timeout: 10 * time.Second}}
	app.cmd = exec.Command(cairoBin, append([]string{"serve", filepath.Join(dir, "server.php"), "--offload-threads", "1"}, args...)...)
	app.cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+app.addr), env...)
	app.cmd.Stdout, app.cmd.Stderr = os.Stderr, io.MultiWriter(os.Stderr, &app.logs)
	if err := app.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		app.client.CloseIdleConnections()
		_ = app.cmd.Process.Signal(os.Interrupt)
		_ = app.cmd.Wait()
	})
	if err := waitFor(app.addr, 10*time.Second); err != nil {
		t.Fatal(err)
	}
	return app
}

// get is the status and the body of a GET, or 0 when the server did not
// answer.
func (a *reloadApp) get(path string) (int, string) {
	resp, err := a.client.Get("http://" + a.addr + path)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// slow begins a request that waits in PHP, and returns once PHP has begun
// to answer it. The function it returns waits for the rest of the answer.
func (a *reloadApp) slow(seconds string) (rest func() string) {
	a.t.Helper()
	resp, err := a.client.Get("http://" + a.addr + "/slow?seconds=" + seconds)
	if err != nil {
		a.t.Fatal(err)
	}
	return func() string {
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		if err != nil {
			return err.Error()
		}
		return string(b)
	}
}

// answers waits until path answers with body.
func (a *reloadApp) answers(path, body string) {
	a.t.Helper()
	var code int
	var got string
	waitUntil(a.t, path+" answers "+body, func() bool {
		code, got = a.get(path)
		return code == 200 && got == body
	})
}

// logged waits until the server's log has text, n times.
func (a *reloadApp) logged(text string, n int) {
	a.t.Helper()
	waitUntil(a.t, "the log says "+text, func() bool { return strings.Count(a.logs.String(), text) >= n })
}

// greet changes the text of greeting() on disk.
func (a *reloadApp) greet(text string) {
	a.t.Helper()
	a.write("greeting.php", "<?php\n\nfunction greeting(): string\n{\n    return '"+text+"';\n}\n")
}

// write replaces a file of the app the way an editor or a deploy does: the
// whole file at once.
func (a *reloadApp) write(name, code string) {
	a.t.Helper()
	next := filepath.Join(a.dir, name+".next")
	if err := os.WriteFile(next, []byte(code), 0o644); err != nil {
		a.t.Fatal(err)
	}
	if err := os.Rename(next, filepath.Join(a.dir, name)); err != nil {
		a.t.Fatal(err)
	}
}

// declare adds a route to server.php: another declaration than the servers
// were built from.
func (a *reloadApp) declare(path, body string) {
	a.t.Helper()
	code, err := os.ReadFile(filepath.Join(a.dir, "server.php"))
	if err != nil {
		a.t.Fatal(err)
	}
	route := "$http->get('" + path + "', fn (): Response => Response::text('" + body + "'));\n\nreturn $app;"
	a.write("server.php", strings.Replace(string(code), "return $app;", route, 1))
}

// hammer sends requests to path, one after the other, until the function it
// returns is called, which reports the answers that were not 200 with one of
// the bodies. It sends ten at least: a reload may be over within two, and
// the ones after it are answered by the new threads.
func (a *reloadApp) hammer(path string, bodies ...string) (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for sent := 0; ; sent++ {
			select {
			case <-done:
				if sent >= 10 {
					return
				}
			default:
			}
			code, body := a.get(path)
			ok := code == 200
			for _, want := range bodies {
				ok = ok && body != want
			}
			if code != 200 || ok {
				a.t.Errorf("%s during the reload: %d %q, want 200 and one of %q", path, code, body, bodies)
				return
			}
		}
	}()
	return func() { close(done); wg.Wait() }
}

// With --watch, a changed file is the code of the next request, no request
// is refused or fails while the threads are replaced, the offload threads
// get the code too, and a request that waits in PHP ends with the code it
// began with.
func TestWatchReloadsTheCode(t *testing.T) {
	for _, mode := range []string{"fiber", "isolated"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			copyReload(t, dir)
			app := serveReload(t, dir, []string{"CAIRO_CONCURRENCY=" + mode}, "--threads", "3", "--watch")
			app.answers("/", "hello")
			app.answers("/offload", "hello")

			// Isolated mode has one request on a thread: one may wait there.
			var held []func() string
			for n := map[string]int{"fiber": 6, "isolated": 1}[mode]; n > 0; n-- {
				held = append(held, app.slow("1.5"))
			}
			stopRoot, stopOffload := app.hammer("/", "hello", "changed"), app.hammer("/offload", "hello", "changed")
			app.greet("changed")
			app.logged("php code reloaded", 1)
			app.answers("/", "changed")
			app.answers("/offload", "changed")
			stopRoot()
			stopOffload()
			for _, rest := range held {
				if body := rest(); body != "began hello" {
					t.Errorf("a request that began before the reload answered %q, want the code it began with", body)
				}
			}

			// A second change, right after the first.
			app.greet("again")
			app.logged("php code reloaded", 2)
			app.answers("/", "again")
			app.answers("/offload", "again")
			if log := app.logs.String(); strings.Contains(log, "level=ERROR") || strings.Contains(log, "level=WARN") {
				t.Errorf("the reloads logged a warning or an error:\n%s", log)
			}
		})
	}
}

// Code that does not start replaces nothing: the server runs on with the
// code it has, says why, and takes the next change.
//
// A thread that is recycled meanwhile (here every 5 requests) reads the
// broken code too: its replacement does not start, and the old thread stays
// in its place instead of the server stopping after five tries.
func TestReloadKeepsTheCodeThatRuns(t *testing.T) {
	dir := t.TempDir()
	copyReload(t, dir)
	app := serveReload(t, dir, []string{"CAIRO_MAX_REQUESTS=5"}, "--threads", "2", "--watch")
	app.answers("/", "hello")
	app.answers("/offload", "hello") // the offload thread has the code too

	app.write("greeting.php", "<?php\n\nfunction greeting(): string\n{\n    return 'broken'\n}\n")
	app.logged("php code not reloaded", 1)
	if log := app.logs.String(); !strings.Contains(log, "Parse error") {
		t.Errorf("the log does not say why the code did not start:\n%s", log)
	}
	for i := 0; i < 40; i++ {
		if code, body := app.get("/"); code != 200 || body != "hello" {
			t.Fatalf("after the refused reload: %d %q, want the old code", code, body)
		}
	}
	if code, body := app.get("/offload"); code != 200 || body != "hello" {
		t.Errorf("/offload after the refused reload: %d %q, want the old code", code, body)
	}
	app.logged("php thread not replaced", 1)
	if log := app.logs.String(); strings.Contains(log, "keeps stopping") {
		t.Errorf("a recycled thread that could not start stopped the server:\n%s", log)
	}

	app.greet("fixed")
	app.answers("/", "fixed")
}

// A changed declaration (here, a new route) needs a new process: --watch
// stops the server as a signal would and starts it anew in the same process.
func TestWatchRestartsForANewDeclaration(t *testing.T) {
	app := startReload(t, "--threads", "1", "--watch")
	app.answers("/", "hello")
	app.declare("/added", "added")
	app.answers("/added", "added")
	app.logged("restarting in place", 1)
	app.logged("watching for changes", 2) // the new process watches too

	app.greet("changed")
	app.answers("/", "changed")
	if log := app.logs.String(); strings.Contains(log, "level=ERROR") {
		t.Errorf("the restart logged an error:\n%s", log)
	}
}

// A .env file that changes needs a new process too: what PHP has put in
// the process's environment with putenv() stays there, and a library that
// reads the file leaves alone what is set already.
func TestWatchRestartsForTheEnvironment(t *testing.T) {
	dir := t.TempDir()
	copyReload(t, dir)
	app := &reloadApp{t: t, dir: dir}
	app.write(".env", "GREETING=one\n")
	// As vlucas/phpdotenv does: the file's values, unless they are set.
	app.write("greeting.php", `<?php

foreach (parse_ini_file(__DIR__ . '/.env') as $name => $value) {
    if (getenv($name) === false) {
        putenv("$name=$value");
    }
}

function greeting(): string
{
    return (string) getenv('GREETING');
}
`)
	app = serveReload(t, dir, nil, "--threads", "2", "--watch")
	app.answers("/", "one")
	app.write(".env", "GREETING=two\n")
	app.answers("/", "two")
	app.logged("the environment files changed", 1)
}

// SIGUSR1 reloads once, for a deploy. It never restarts: a changed
// declaration is refused, and the server runs on.
func TestReloadSignal(t *testing.T) {
	app := startReload(t, "--threads", "2")
	app.answers("/", "hello")

	app.greet("changed")
	if code, body := app.get("/"); code != 200 || body != "hello" {
		t.Fatalf("before the signal: %d %q, want the code the server started with", code, body)
	}
	stop := app.hammer("/", "hello", "changed")
	if err := app.cmd.Process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	app.logged("php code reloaded", 1)
	stop()
	// Every thread has the code once the reload is done.
	for i := 0; i < 20; i++ {
		if code, body := app.get("/"); code != 200 || body != "changed" {
			t.Fatalf("after the reload: %d %q", code, body)
		}
	}
	if code, body := app.get("/offload"); code != 200 || body != "changed" {
		t.Errorf("/offload after the reload: %d %q", code, body)
	}

	app.declare("/added", "added")
	if err := app.cmd.Process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	app.logged("php code not reloaded", 1)
	app.logged("restart it", 1)
	if code, body := app.get("/"); code != 200 || body != "changed" {
		t.Errorf("after the refused reload: %d %q", code, body)
	}
	if code, _ := app.get("/added"); code != 404 {
		t.Errorf("/added after the refused reload: status %d, want 404", code)
	}
}

// A deploy that points a link at a new release and sends the signal is
// served from the new release.
func TestReloadFollowsALink(t *testing.T) {
	root := t.TempDir()
	for _, release := range []string{"one", "two"} {
		copyReload(t, filepath.Join(root, release))
	}
	current := filepath.Join(root, "current")
	if err := os.Symlink("one", current); err != nil {
		t.Fatal(err)
	}
	app := serveReload(t, current, nil, "--threads", "2")
	app.answers("/where", "one")

	next := filepath.Join(root, "next")
	if err := os.Symlink("two", next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, current); err != nil {
		t.Fatal(err)
	}
	if err := app.cmd.Process.Signal(syscall.SIGUSR1); err != nil {
		t.Fatal(err)
	}
	app.logged("php code reloaded", 1)
	for i := 0; i < 20; i++ {
		if code, body := app.get("/where"); code != 200 || body != "two" {
			t.Fatalf("after the reload: %d %q, want the new release", code, body)
		}
	}
}

// --watch-path names what is watched instead of the server file's
// directory; the server file itself always is.
func TestWatchPath(t *testing.T) {
	dir := t.TempDir()
	copyReload(t, dir)
	app := serveReload(t, dir, nil, "--threads", "1", "--watch-path", filepath.Join(dir, "greeting.php"))
	app.answers("/", "hello")
	app.greet("changed")
	app.answers("/", "changed")
	app.declare("/added", "added")
	app.answers("/added", "added")
}

// filler is half a megabyte of PHP functions whose names begin with name.
func filler(name string) string {
	var code strings.Builder
	for i := 0; i < 4000; i++ {
		n := strconv.Itoa(i)
		code.WriteString("function " + name + "_" + n + "(): string { static $t = ['" + strings.Repeat(name+"x", 16) + "', " + n + "]; return $t[0]; }\n")
	}
	return code.String()
}

// reloadsUntilRestart calls change and sends the reload signal, again and
// again, until the server starts anew in place, twelve times at most. It
// returns how many times, and whether the server did.
func (a *reloadApp) reloadsUntilRestart(change func(v int)) (reloads int, restarted bool) {
	a.t.Helper()
	for v := 1; v <= 12; v++ {
		change(v)
		if err := a.cmd.Process.Signal(syscall.SIGUSR1); err != nil {
			a.t.Fatal(err)
		}
		waitUntil(a.t, "the reload is done", func() bool {
			log := a.logs.String()
			restarted = strings.Contains(log, "restarting in place")
			return restarted || strings.Count(log, "php code reloaded") >= v
		})
		if restarted {
			a.logged("http server listening", 2)
			if log := a.logs.String(); strings.Contains(log, "level=ERROR") {
				a.t.Errorf("the restart logged an error:\n%s", log)
			}
			return v, true
		}
	}
	return 12, false
}

// The new code goes into opcache beside the old, which threads still run.
// A blue-green deploy writes each release over the one before the last, in
// the other of two directories, and points a link at it: the old copy of
// each file it overwrites is waste in the cache, and once the cache is full
// opcache asks for its restart while the first new thread reads the code.
// The reload then gives the server a new process, whose cache is empty,
// instead of a thread that would wipe the cache under the others
// (startgate.h). A PHP older than 8.4 gives no sign of that restart, so the
// threads of a reload keep out of opcache there, and no number of releases
// fills it.
//
// A full cache with too little waste for opcache.max_wasted_percentage is
// not restarted: opcache leaves the new files out. Each release to a new
// directory never wastes enough, but PHP 8.5.0 to 8.5.12 and 8.6.0 restart
// anyway: their threads after the first refuse opcache.memory_consumption
// (php-src GH-22216) and count all waste as too much.
func TestReloadThatFillsOpcacheRestartsInPlace(t *testing.T) {
	if os.Getenv("CAIRO_TEST_NO_OPCACHE") != "" {
		t.Skip("this binary has no opcache")
	}
	root := t.TempDir()
	slot := func(v int) string { return "slot" + strconv.Itoa(v%2) }
	release := func(v int) string {
		name := "r" + strconv.Itoa(v)
		copyReload(t, filepath.Join(root, slot(v)))
		code := "<?php\n\nfunction greeting(): string\n{\n    return '" + name + "';\n}\n" + filler(name)
		file := filepath.Join(root, slot(v), "greeting.php")
		if err := os.WriteFile(file, []byte(code), 0o644); err != nil {
			t.Fatal(err)
		}
		// opcache tells versions of a file apart by the second.
		at := time.Unix(1_700_000_000+int64(v), 0)
		if err := os.Chtimes(file, at, at); err != nil {
			t.Fatal(err)
		}
		return slot(v)
	}
	current := filepath.Join(root, "current")
	if err := os.Symlink(release(0), current); err != nil {
		t.Fatal(err)
	}
	ini, _ := filepath.Abs("testdata/opcache/php.ini")
	app := serveReload(t, current, nil, "--threads", "2", "--php-ini", ini)
	app.answers("/where", slot(0))

	last, restarted := app.reloadsUntilRestart(func(v int) {
		next := filepath.Join(root, "next")
		if err := os.Symlink(release(v), next); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(next, current); err != nil {
			t.Fatal(err)
		}
	})
	if want := opcacheTellsOfRestart(t); restarted != want {
		t.Fatalf("restarted in place: %v after %d reloads, want %v", restarted, last, want)
	}
	if restarted {
		app.logged("opcache's memory is full", 1)
	}
	app.answers("/where", slot(last))
	app.answers("/", "r"+strconv.Itoa(last))
}
