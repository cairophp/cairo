package test

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// nonblockingServer serves examples/nonblocking on one PHP thread, with
// ext-sockets at level ("turns", "connection" or "concurrent" from
// App::nonBlocking(), "loaded": no line of the app, "off": App::blocking(),
// "unlisted": no loaded extension is listed) and what else env says.
type nonblockingServer struct {
	addr string
	logs *syncBuffer
}

func startNonblocking(t *testing.T, level string, env ...string) nonblockingServer {
	t.Helper()
	return serveOnOneThread(t, "../examples/nonblocking/server.php", append(env, "CAIRO_NB_LEVEL="+level)...)
}

// serveOnOneThread serves file on one PHP thread.
func serveOnOneThread(t *testing.T, file string, env ...string) nonblockingServer {
	t.Helper()
	return serveIn(t, "", freeAddr(), []string{file}, env...)
}

// serveIn serves what args name on one PHP thread, with dir as the server's
// working directory ("": the tests' own). A declared app reads addr from
// CAIRO_HTTP; a folder has it in args.
func serveIn(t *testing.T, dir, addr string, args []string, env ...string) nonblockingServer {
	t.Helper()
	return serveArgsIn(t, dir, addr, append(args, "--threads", "1", "--offload-threads", "1"), env...)
}

// serveArgsIn is serveIn with the threads that args and the app name.
func serveArgsIn(t *testing.T, dir, addr string, args []string, env ...string) nonblockingServer {
	t.Helper()
	s := nonblockingServer{addr: addr, logs: &syncBuffer{}}
	cmd := exec.Command(cairoBin, append([]string{"serve"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "CAIRO_HTTP="+s.addr), env...)
	cmd.Stdout, cmd.Stderr = os.Stderr, s.logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(s.addr, 10*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, s.logs.String())
	}
	return s
}

// fetch returns the body of path, which must answer 200.
func (s nonblockingServer) fetch(path string) (string, error) {
	resp, err := http.Get("http://" + s.addr + path)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("GET %s: status %d: %s\n%s", path, resp.StatusCode, body, s.logs.String())
	}
	return string(body), nil
}

// decode reads the JSON answer body into out.
func decode(t *testing.T, body string, out any) {
	t.Helper()
	if err := json.Unmarshal([]byte(body), out); err != nil {
		t.Fatalf("%s: %v", body, err)
	}
}

// together makes n requests of path at once and returns how long all of
// them took; each must answer want.
func (s nonblockingServer) together(n int, path, want string) (time.Duration, error) {
	start := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if body, err := s.fetch(path); err != nil {
				errs <- err
			} else if !strings.Contains(body, want) {
				errs <- fmt.Errorf("GET %s: %q, want %q", path, body, want)
			}
		}()
	}
	wg.Wait()
	close(errs)
	return time.Since(start), <-errs
}

// whileWaiting starts a request of path, and once the server has it asks
// for /ping, which must not wait for it: the thread is free. Returns the
// answer of path.
func (s nonblockingServer) whileWaiting(t *testing.T, path string) string {
	t.Helper()
	type answer struct {
		body string
		err  error
	}
	slow := make(chan answer, 1)
	go func() {
		body, err := s.fetch(path)
		slow <- answer{body, err}
	}()
	time.Sleep(100 * time.Millisecond) // the slow request is in its wait by now
	start := time.Now()
	if _, err := s.fetch("/ping"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 150*time.Millisecond {
		t.Errorf("/ping took %s while %s waited: the thread was held", took.Round(time.Millisecond), path)
	}
	a := <-slow
	if a.err != nil {
		t.Fatal(a.err)
	}
	return a.body
}

// linesAfter serves connections that get "re:" and their line back, d after
// each line they send.
func linesAfter(t *testing.T, d time.Duration) string {
	t.Helper()
	return serveConns(t, func(c *net.TCPConn) {
		var line string
		for {
			if _, err := fmt.Fscanln(c, &line); err != nil {
				return
			}
			time.Sleep(d)
			fmt.Fprintln(c, "re:"+line)
		}
	})
}

// What Cairo lists itself suspends only the fiber, with nothing declared:
// stream_select(), the output and the exit of a command, a write to a pipe
// that is full, and a file lock that someone else holds.
func TestWaitsOnCairosListSuspendOnlyTheFiber(t *testing.T) {
	s := startNonblocking(t, "off")

	for _, c := range []struct {
		n          int
		path, want string
	}{
		{50, "/select", `"ready":0`},
		{20, "/exec?secs=1", "done"},
	} {
		took, err := s.together(c.n, c.path, c.want)
		if err != nil {
			t.Fatal(err)
		}
		if took > 2500*time.Millisecond {
			t.Errorf("%d requests of %s, 1s each, on one thread took %s", c.n, c.path, took.Round(time.Millisecond))
		}
	}

	var pipe map[string]any
	decode(t, s.whileWaiting(t, "/pipe"), &pipe)
	if pipe["written"] != float64(1<<20) || pipe["counted"] != float64(1<<20) || pipe["exit"] != float64(0) {
		t.Errorf("a megabyte written to a child that reads late: %v", pipe)
	}

	file := filepath.Join(t.TempDir(), "lock")
	held, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	if err := syscall.Flock(int(held.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(500*time.Millisecond, func() { _ = syscall.Flock(int(held.Fd()), syscall.LOCK_UN) })
	var lock map[string]any
	decode(t, s.whileWaiting(t, "/lock?file="+url.QueryEscape(file)), &lock)
	if waited, _ := lock["waited"].(float64); lock["locked"] != true || waited < 0.3 {
		t.Errorf("flock() of a file locked for 0.5s: %v", lock)
	}
}

// A listed extension's call waits on the fiber and is otherwise the call
// that blocks: the socket's own timeout ends a read, a send returns once all
// is sent, and MSG_WAITALL fills the buffer.
func TestListedCallsBehaveAsTheCallsThatBlock(t *testing.T) {
	for _, level := range []string{"turns", "connection", "concurrent"} {
		t.Run(level, func(t *testing.T) {
			s := startNonblocking(t, level)

			silent := serveConns(t, func(c *net.TCPConn) { _, _ = io.Copy(io.Discard, c) })
			var timeout map[string]any
			decode(t, s.whileWaiting(t, "/sockets/timeout?addr="+silent), &timeout)
			took, _ := timeout["took"].(float64)
			if timeout["read"] != false || timeout["errno"] != float64(syscall.EAGAIN) || took < 0.1 || took > 0.4 {
				t.Errorf("a read with SO_RCVTIMEO of 0.15s from a silent peer: %v", timeout)
			}

			// Takes the 4 MiB late, then answers in two halves.
			late := serveConns(t, func(c *net.TCPConn) {
				time.Sleep(300 * time.Millisecond)
				if _, err := io.CopyN(io.Discard, c, 4<<20); err != nil {
					return
				}
				_, _ = c.Write([]byte("01234"))
				time.Sleep(200 * time.Millisecond)
				_, _ = c.Write([]byte("56789"))
				_, _ = io.Copy(io.Discard, c)
			})
			var whole map[string]any
			decode(t, s.whileWaiting(t, "/sockets/whole?addr="+late), &whole)
			if whole["sent"] != float64(4<<20) || whole["received"] != float64(10) || whole["data"] != "0123456789" {
				t.Errorf("socket_send() of 4 MiB and socket_recv() of 10 bytes with MSG_WAITALL: %v", whole)
			}
		})
	}
}

// Fibers take turns in a listed extension: one is inside at a time, so a
// connection that tasks share answers each its own, and the thread serves
// every other request meanwhile.
func TestListedExtensionTakesTurns(t *testing.T) {
	s := startNonblocking(t, "turns")

	body, err := s.fetch("/sockets/shared?addr=" + linesAfter(t, 100*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if body != `["re:a","re:b","re:c"]` {
		t.Errorf("three tasks on one connection: %s", body)
	}

	// Five requests of 0.3s each go one after the other, and /ping does
	// not wait for any of them.
	peer := pongAfter(t)
	type result struct {
		took time.Duration
		err  error
	}
	done := make(chan result, 1)
	go func() {
		took, err := s.together(5, "/sockets/ask?secs=0.3&addr="+peer, "pong")
		done <- result{took, err}
	}()
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	if _, err := s.fetch("/ping"); err != nil {
		t.Fatal(err)
	}
	if took := time.Since(start); took > 150*time.Millisecond {
		t.Errorf("/ping took %s while fibers took turns: the thread was held", took.Round(time.Millisecond))
	}
	r := <-done
	if r.err != nil {
		t.Fatal(r.err)
	}
	if r.took < 1400*time.Millisecond {
		t.Errorf("five waits of 0.3s in an extension that takes turns took %s: they overlapped", r.took.Round(time.Millisecond))
	}
}

// With concurrent: true the fibers are inside the extension together: 50
// requests that each wait 1s on a connection of their own, on one thread,
// finish in about 1s.
func TestListedExtensionConcurrent(t *testing.T) {
	s := startNonblocking(t, "concurrent")
	took, err := s.together(50, "/sockets/ask?secs=1&addr="+pongAfter(t), "pong")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("50 requests waiting 1s each in ext-sockets on one thread: %s", took.Round(time.Millisecond))
	if took > 2500*time.Millisecond {
		t.Errorf("took %s; the waits did not overlap", took.Round(time.Millisecond))
	}
}

// A classic request runs beside its async() tasks, and a thread serves one
// PHP request after the other there: the tasks take turns with it, and the
// second request finds nothing left of the first.
func TestListedExtensionInClassicMode(t *testing.T) {
	s := startNonblocking(t, "turns", "CAIRO_CONCURRENCY=classic")
	peer := linesAfter(t, 50*time.Millisecond)
	for i := 0; i < 3; i++ {
		body, err := s.fetch("/sockets/shared?addr=" + peer)
		if err != nil {
			t.Fatal(err)
		}
		if body != `["re:a","re:b","re:c"]` {
			t.Errorf("request %d, three tasks on one connection: %s", i, body)
		}
	}
}

// The connect of a listed PDO driver waits on the fiber as its queries do:
// PDO knows the driver of a connection only once it is connected, so the
// call that connects is matched by its DSN.
func TestListedPDODriverConnectsOnTheFiber(t *testing.T) {
	// Linked into the binary, libpq waits through Cairo's own hook only,
	// which the fixture turns off.
	if libs, err := exec.Command("ldd", cairoBin).Output(); err != nil || !strings.Contains(string(libs), "libpq.so") {
		t.Skip("needs libpq as a shared library")
	}
	// Takes the connection and hangs up half a second later.
	silent := serveConns(t, func(c *net.TCPConn) { time.Sleep(500 * time.Millisecond) })
	for _, level := range []string{"turns", "concurrent"} {
		s := serveOnOneThread(t, "testdata/nonblocking-pdo/server.php", "CAIRO_NB_LEVEL="+level)
		for _, how := range []string{"", "&static=1"} {
			var got map[string]any
			decode(t, s.whileWaiting(t, "/connect?addr="+silent+how), &got)
			if got["supported"] == false {
				continue // PDO::connect() is PHP 8.4's
			}
			if waited, _ := got["waited"].(float64); got["failed"] != true || waited < 0.3 || waited > 2 {
				t.Errorf("%s, connect%s to a server that hangs up after 0.5s: %v", level, how, got)
			}
		}
	}
}

// A class of the app that extends a listed extension's class waits on the
// fiber in the methods it inherits: PHP copied them into the class before
// the list marked them.
func TestInheritedMethodOfAListedClassSuspendsOnlyTheFiber(t *testing.T) {
	for _, level := range []string{"turns", "concurrent"} {
		fifo := filepath.Join(t.TempDir(), "lines")
		if err := syscall.Mkfifo(fifo, 0o600); err != nil {
			t.Fatal(err)
		}
		// Both ends, so that neither this open nor PHP's waits for the other.
		w, err := os.OpenFile(fifo, os.O_RDWR, 0)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { w.Close() })
		s := serveOnOneThread(t, "testdata/nonblocking-inherited/server.php", "CAIRO_NB_LEVEL="+level)
		time.AfterFunc(500*time.Millisecond, func() { fmt.Fprintln(w, "hello") })
		var got struct {
			Line   string
			Waited float64
		}
		decode(t, s.whileWaiting(t, "/line?fifo="+url.QueryEscape(fifo)), &got)
		if got.Line != "hello" || got.Waited < 0.3 || got.Waited > 2 {
			t.Errorf("%s: a line written after 0.5s: %+v", level, got)
		}
	}
}

// The entry that names a function counts for it, whichever of the two the
// app listed first: with ext-sockets taking turns and socket_read()
// concurrent, five reads of 0.3s overlap, and three waits in socket_recv()
// go one after the other.
func TestEntryOfAFunctionComesBeforeItsExtensions(t *testing.T) {
	for _, order := range []string{"extension-first", "function-first"} {
		s := serveOnOneThread(t, "testdata/nonblocking-entries/server.php", "CAIRO_NB_ORDER="+order)
		peer := pongAfter(t)
		took, err := s.together(5, "/ask?secs=0.3&addr="+peer, "pong")
		if err != nil {
			t.Fatal(err)
		}
		if took > time.Second {
			t.Errorf("%s: five reads of 0.3s with socket_read() concurrent took %s: they took turns", order, took.Round(time.Millisecond))
		}
		took, err = s.together(3, "/ask?with=recv&secs=0.3&addr="+peer, "pong")
		if err != nil {
			t.Fatal(err)
		}
		if took < 800*time.Millisecond {
			t.Errorf("%s: three waits of 0.3s in socket_recv() took %s: they overlapped", order, took.Round(time.Millisecond))
		}
	}
}

// An extension that is not listed blocks the thread, and detectBlocking()
// names the function and the extension that did: one that App::blocking()
// took off the list ("off"), and a loaded one where the app turned
// Hook::LOADED off ("unlisted").
func TestBlockingReportNamesTheFunction(t *testing.T) {
	for _, level := range []string{"off", "unlisted"} {
		s := startNonblocking(t, level, "CAIRO_DETECT_BLOCKING=0.1")
		if body, err := s.fetch("/sockets/ask?secs=0.3&addr=" + pongAfter(t)); err != nil || body != "pong" {
			t.Fatalf("%s: %q, %v", level, body, err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for !strings.Contains(s.logs.String(), "function=socket_read") && time.Now().Before(deadline) {
			time.Sleep(20 * time.Millisecond)
		}
		logs := s.logs.String()
		if !strings.Contains(logs, "a blocking call held the PHP thread") || !strings.Contains(logs, "function=socket_read") || !strings.Contains(logs, "extension=sockets") {
			t.Fatalf("%s: no report that names socket_read of ext-sockets:\n%s", level, logs)
		}
	}
}
