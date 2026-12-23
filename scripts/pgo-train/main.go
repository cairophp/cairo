// Command pgo-train runs the pages that PHP's profile is made from. A
// release compiles PHP with the counts of this run (PHP_PGO in
// scripts/build-static.sh), so that gcc lays PHP's code out for what a
// request runs. It is given the counting binary, which the stage pgo-train of
// Dockerfile.static and Dockerfile.gnu builds, and from the module's root
//
//	go run ./scripts/pgo-train /out/cairo
//
// serves each app below with it and asks for each of its pages, from 32
// connections for 8 seconds a page. The binary writes its counts as it ends,
// so the run fails unless every answer was a 200 and each server ended by
// itself with status 0: the counts of a server that answered errors, or that
// had to be killed, are no profile to build a release from.
//
// The apps are code of this repository alone, the training app beside this
// file and the classic example, and the requests go to 127.0.0.1 and nowhere
// else: what runs here shapes the binary, so nothing here is somebody else's.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// app is one server to train with: the directory of its server.php, from the
// module's root, and the pages to ask it for.
type app struct {
	dir   string
	paths []string
}

var apps = []app{
	{"scripts/pgo-train", []string{"/hello", "/products?page=2", "/api/products/t3", "/form?email=bad", "/text", "/error"}},
	{"examples/classic", []string{"/index.php", "/form.php", "/headers.php", "/blog/"}},
}

// How long a server has to answer its first request, and to end once it was
// told to: a counting binary is slow, and it writes its counts on the way out.
const (
	startTime = time.Minute
	stopTime  = time.Minute
)

func main() {
	each := flag.Duration("for", 8*time.Second, "how long each page is asked for")
	conns := flag.Int("conns", 32, "connections that ask at a time")
	flag.Parse()
	if flag.NArg() != 1 || *each <= 0 || *conns < 1 {
		fatal(errors.New("usage: pgo-train [-for 8s] [-conns 32] /path/to/cairo"))
	}
	bin, err := filepath.Abs(flag.Arg(0))
	if err != nil {
		fatal(err)
	}
	ini, err := filepath.Abs("scripts/pgo-train/php.ini")
	if err != nil {
		fatal(err)
	}
	for _, a := range apps {
		n, err := train(bin, ini, a, *each, *conns)
		if err != nil {
			fatal(fmt.Errorf("%s: %w", a.dir, err))
		}
		fmt.Printf("%s: %d requests\n", a.dir, n)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "pgo-train:", err)
	os.Exit(1)
}

// train serves one app, asks for its pages and has the server end.
func train(bin, ini string, a app, each time.Duration, conns int) (int64, error) {
	addr, err := freeAddr()
	if err != nil {
		return 0, err
	}
	s, err := start(bin, ini, a.dir, addr)
	if err != nil {
		return 0, err
	}
	asked, err := s.ask("http://"+addr, a.paths, each, conns)
	if err != nil {
		s.kill()
		return 0, err
	}
	return asked, s.stop()
}

// freeAddr is a port of this machine's that nothing listens on.
func freeAddr() (string, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer l.Close()
	return l.Addr().String(), nil
}

// server is the binary serving one app.
type server struct {
	cmd    *exec.Cmd
	ended  chan struct{} // closed once the process has ended
	status error         // how it ended, once ended is closed
}

func start(bin, ini, dir, addr string) (*server, error) {
	cmd := exec.Command(bin, "serve", "--php-ini", ini, "server.php")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr)
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	s := &server{cmd: cmd, ended: make(chan struct{})}
	go func() {
		s.status = cmd.Wait()
		close(s.ended)
	}()
	return s, nil
}

func (s *server) kill() {
	_ = s.cmd.Process.Kill()
	<-s.ended
}

// stop ends the server as a deployment does, with SIGTERM, which is the end
// that writes the counts.
func (s *server) stop() error {
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		s.kill()
		return err
	}
	select {
	case <-s.ended:
	case <-time.After(stopTime):
		s.kill()
		return fmt.Errorf("the server had not ended %s after SIGTERM", stopTime)
	}
	if s.status != nil {
		return fmt.Errorf("the server ended badly: %w", s.status)
	}
	return nil
}

// ask waits for the server's first answer and then asks for each page in
// turn, for each long. It returns how many requests were answered.
func (s *server) ask(base string, paths []string, each time.Duration, conns int) (int64, error) {
	client := &http.Client{
		Timeout: 30 * time.Second,
		// 127.0.0.1 alone: no proxy of the environment, and no redirect is followed.
		Transport:     &http.Transport{MaxIdleConnsPerHost: conns, MaxConnsPerHost: conns},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	defer client.CloseIdleConnections()
	if err := s.ready(client, base+paths[0]); err != nil {
		return 0, err
	}
	var asked int64
	for _, path := range paths {
		n, err := load(client, base+path, each, conns)
		if err != nil {
			return 0, err
		}
		asked += n
	}
	select {
	case <-s.ended:
		return 0, fmt.Errorf("the server ended while it was asked: %v", s.status)
	default:
		return asked, nil
	}
}

// ready asks until the server answers, which it does once PHP has started.
func (s *server) ready(client *http.Client, url string) error {
	deadline := time.Now().Add(startTime)
	for {
		err := get(client, url)
		if err == nil {
			return nil
		}
		select {
		case <-s.ended:
			return fmt.Errorf("the server ended before it answered: %v", s.status)
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("no answer after %s: %w", startTime, err)
		}
	}
}

// load asks for one page from conns connections until the time is over. A
// request under way is not cut: each connection ends after an answer.
func load(client *http.Client, url string, each time.Duration, conns int) (int64, error) {
	var (
		asked  atomic.Int64
		failed atomic.Pointer[error]
		wg     sync.WaitGroup
	)
	deadline := time.Now().Add(each)
	for range conns {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for failed.Load() == nil {
				if err := get(client, url); err != nil {
					failed.CompareAndSwap(nil, &err)
					return
				}
				asked.Add(1)
				if time.Now().After(deadline) {
					return
				}
			}
		}()
	}
	wg.Wait()
	if err := failed.Load(); err != nil {
		return 0, *err
	}
	return asked.Load(), nil
}

// get asks for a page and reads its answer to the end. Anything but a 200 is
// an error: a page that fails is not the code a profile is for.
func get(client *http.Client, url string) error {
	resp, err := client.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: status %d", url, resp.StatusCode)
	}
	return nil
}
