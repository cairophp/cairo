package test

import (
	"bufio"
	"bytes"
	"crypto/md5"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// Large bodies are not copied on their way: PHP reads a request's out of
// Go's memory, and Go writes an answer's out of PHP's. So clients of every
// kind come at once here, those that send or read slowly and those that
// leave in the middle of either, while the PHP threads that hold the bodies
// are replaced, reload their code and die. Every client that stays gets its
// own bytes, no thread waits for one that does not read, and the server
// stops at once. CAIRO_TEST_FUZZ is how long each mode takes ("60s").
func TestLargeBodiesToAndFromClientsOfEveryKind(t *testing.T) {
	long := 4 * time.Second
	if d, err := time.ParseDuration(os.Getenv("CAIRO_TEST_FUZZ")); err == nil {
		long = d
	}
	for _, mode := range []string{"fibers", "isolated", "classic"} {
		for _, fatal := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s fatal=%v", mode, fatal), func(t *testing.T) {
				t.Parallel()
				fuzzBodies(t, mode, fatal, long)
			})
		}
	}
}

func fuzzBodies(t *testing.T, mode string, fatal bool, long time.Duration) {
	addr, logs := freeAddr(), &syncBuffer{}
	cmd := exec.Command(cairoBin, "serve", "testdata/bodies/server.php", "--offload-threads", "1", "--grace", "5s")
	cmd.Env = append(os.Environ(), "CAIRO_HTTP="+addr, "CAIRO_MODE="+mode)
	cmd.Stdout, cmd.Stderr = os.Stderr, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	if err := waitFor(addr, 30*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, logs.String())
	}

	until := time.Now().Add(long)
	var served atomic.Int64
	var wg sync.WaitGroup
	for client := range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := bodyClient{addr: addr, rnd: rand.New(rand.NewPCG(uint64(client), uint64(until.UnixNano()))), fatal: fatal, served: &served}
			for time.Now().Before(until) {
				if err := c.connection(); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for time.Now().Before(until) {
		time.Sleep(700 * time.Millisecond)
		_ = cmd.Process.Signal(syscall.SIGUSR1)
	}
	wg.Wait()
	if n := served.Load(); n < 50 {
		t.Errorf("%d answers in %v", n, long)
	}
	// Clients that take nothing, while every thread is replaced and then ends.
	for range 8 {
		conn, err := net.Dial("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		defer conn.Close()
		fmt.Fprintf(conn, "GET /new?n=6000000 HTTP/1.1\r\nHost: x\r\n\r\n")
	}
	if err := waitForAnswer("http://"+addr+"/ok", "ok", 10*time.Second); err != nil {
		t.Errorf("the server after its clients: %v", err)
	}
	_ = cmd.Process.Signal(os.Interrupt)
	select {
	case err := <-ended:
		if err != nil {
			t.Errorf("the server ended with %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Error("the server did not stop")
		_ = cmd.Process.Signal(syscall.SIGQUIT)
		<-ended
	}
	if log := logs.String(); t.Failed() || strings.Contains(log, "panic") || strings.Contains(log, "Sanitizer") || strings.Contains(log, "SIG") {
		t.Errorf("the server's log:\n%.20000s", log)
	}
}

type bodyClient struct {
	addr   string
	rnd    *rand.Rand
	fatal  bool // threads die: a request can be answered 500, or not at all
	served *atomic.Int64
}

// connection makes a few requests on one connection.
func (c *bodyClient) connection() error {
	slow := c.rnd.IntN(3) == 0
	dialer := net.Dialer{}
	if slow {
		dialer.Control = farAway
	}
	conn, err := dialer.Dial("tcp", c.addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(30 * time.Second))
	in := bufio.NewReader(conn)
	if slow {
		in = bufio.NewReader(slowReader{conn})
	}
	for range 1 + c.rnd.IntN(6) {
		stay, err := c.request(conn, in)
		if err != nil {
			return err
		}
		if !stay {
			return nil
		}
	}
	return nil
}

// farAway gives a connection the segments and the window of one over a
// network. The kernel takes megabytes at once for a client on the same
// machine, and the server would never wait for one.
func farAway(_, _ string, raw syscall.RawConn) error {
	return raw.Control(func(fd uintptr) {
		_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_MAXSEG, 1400)
		_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 32<<10)
	})
}

// slowReader takes what has arrived a piece at a time, with pauses.
type slowReader struct{ net.Conn }

func (r slowReader) Read(p []byte) (int, error) {
	time.Sleep(time.Millisecond)
	return r.Conn.Read(p[:min(len(p), 32<<10)])
}

// size is one around the sizes from which bodies cross in other ways, or
// any other.
func (c *bodyClient) size() int {
	if c.rnd.IntN(3) == 0 {
		return []int{2 << 10, 16 << 10, 64 << 10}[c.rnd.IntN(3)] + c.rnd.IntN(3) - 1
	}
	return 1 + c.rnd.IntN(16<<c.rnd.IntN(17))
}

// request makes one request, and says whether the connection is good for
// another one. An error is an answer that is not the request's.
func (c *bodyClient) request(conn net.Conn, in *bufio.Reader) (stay bool, err error) {
	n := c.size()
	method, path, want := "GET", "", []byte(nil)
	var body []byte
	switch k := c.rnd.IntN(20); {
	case k < 6:
		method, path, body = "POST", "/echo", c.bytes(n)
		want = body
	case k < 10:
		method, path, body = "POST", "/later", c.bytes(n)
		want = fmt.Appendf(nil, "%x", md5.Sum(body))
	case k == 18 && c.rnd.IntN(8) == 0: // each keeps a thread, where a request has one
		path, want = "/late", bytes.Repeat([]byte("l"), 1<<20)
	case k == 18 && c.rnd.IntN(8) == 0:
		path = "/busy"
	case k == 19 && c.fatal:
		path = "/fatal"
	default:
		path = fmt.Sprintf("%s?n=%d", []string{"/kept", "/new"}[k%2], n)
		if k%2 == 0 {
			n = 1 << (4 + n%17) // few of them, because the server keeps each
			path = fmt.Sprintf("/kept?n=%d", n)
		}
		want = bytes.Repeat([]byte{byte('a' + n%26)}, n)
	}
	if !c.send(conn, method, path, body) {
		return false, nil
	}
	if c.rnd.IntN(4) == 0 {
		time.Sleep(time.Duration(c.rnd.IntN(60)) * time.Millisecond)
	}
	resp, err := http.ReadResponse(in, nil)
	if err != nil {
		return false, c.excuse(fmt.Errorf("%s: no answer: %w", path, err))
	}
	defer resp.Body.Close()
	if c.rnd.IntN(8) == 0 {
		_, _ = io.CopyN(io.Discard, resp.Body, int64(c.rnd.IntN(n)))
		return false, nil
	}
	got, err := io.ReadAll(resp.Body)
	switch {
	case err != nil:
		return false, c.excuse(fmt.Errorf("%s: %d of %d bytes: %w", path, len(got), len(want), err))
	case resp.StatusCode == http.StatusGatewayTimeout: // it waited behind a /late or a /busy, or is one
		return true, nil
	case path == "/fatal" && resp.StatusCode >= 500:
	case resp.StatusCode != http.StatusOK:
		return true, c.excuse(fmt.Errorf("%s (%d bytes): status %d: %.200s", path, n, resp.StatusCode, got))
	case !bytes.Equal(got, want):
		return false, fmt.Errorf("%s: %d bytes that are not the answer's %d", path, len(got), len(want))
	}
	c.served.Add(1)
	return true, nil
}

// excuse is nil for what a client sees of a thread that died.
func (c *bodyClient) excuse(err error) error {
	if c.fatal {
		return nil
	}
	return err
}

func (c *bodyClient) bytes(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(c.rnd.Uint32())
	}
	return b
}

// send writes the request, at once or in pieces, and reports whether all of
// it is on its way: some clients leave before.
func (c *bodyClient) send(conn net.Conn, method, path string, body []byte) bool {
	fmt.Fprintf(conn, "%s %s HTTP/1.1\r\nHost: x\r\nContent-Length: %d\r\n\r\n", method, path, len(body))
	leaves := -1
	if len(body) > 0 && c.rnd.IntN(10) == 0 {
		leaves = c.rnd.IntN(len(body))
	}
	piece := len(body)
	if c.rnd.IntN(3) == 0 {
		piece = 1 + len(body)/(1+c.rnd.IntN(8))
	}
	for sent := 0; sent < len(body); sent += piece {
		if leaves >= 0 && sent >= leaves {
			return false
		}
		if _, err := conn.Write(body[sent:min(sent+piece, len(body))]); err != nil {
			return false
		}
		if piece < len(body) {
			time.Sleep(time.Millisecond)
		}
	}
	return leaves < 0
}
