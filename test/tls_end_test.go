package test

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// What PHP writes to a TLS stream is sent by Go, which still has some of it
// when PHP closes the stream and a slow peer has not read it. A process that
// ends then, a script's or a server's, sends all of it first, and says that
// it was all (close_notify): the peer reads every byte and a clean end.
func TestTLSStreamIsSentBeforeTheProcessEnds(t *testing.T) {
	const bytes = 200_000
	ca := newTestCA(t)
	cert, _, _ := ca.leaf(t, "slow", x509.ExtKeyUsageServerAuth, net.IPv4(127, 0, 0, 1))
	caFile := filepath.Join(ca.dir, "ca.pem")

	t.Run("a script", func(t *testing.T) {
		addr, read := slowTLSServer(t, cert)
		got := runCLI(t, cliRun{args: []string{"php", "testdata/tls-end/send.php", addr, caFile, fmt.Sprint(bytes)}})
		if got.status != 0 || got.stdout != fmt.Sprint(bytes) {
			t.Fatalf("the script wrote %q, status %d\n%s", got.stdout, got.status, got.stderr)
		}
		allRead(t, read, bytes)
	})
	t.Run("a server", func(t *testing.T) {
		addr, read := slowTLSServer(t, cert)
		listen := freeAddr()
		cmd := exec.Command(cairoBin, "serve", "testdata/tls-end/send.php", "--threads", "1")
		cmd.Env = append(os.Environ(), "CAIRO_HTTP="+listen)
		cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
		if err := waitFor(listen, 10*time.Second); err != nil {
			t.Fatal(err)
		}
		q := url.Values{"addr": {addr}, "ca": {caFile}, "bytes": {fmt.Sprint(bytes)}}
		resp, err := http.Get("http://" + listen + "/send?" + q.Encode())
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if string(body) != fmt.Sprint(bytes) {
			t.Fatalf("the request wrote %q", body)
		}
		_ = cmd.Process.Signal(syscall.SIGTERM)
		allRead(t, read, bytes)
	})
}

type tlsRead struct {
	bytes int64
	err   error
}

// slowTLSServer takes one connection, with small buffers, and begins to read
// a second after the handshake: whoever writes to it has ended by then.
func slowTLSServer(t *testing.T, cert tls.Certificate) (string, <-chan tlsRead) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	raw, err := ln.(*net.TCPListener).SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	// Before TCP's handshake, which tells the peer how much fits here and in a
	// segment: the peer's kernel sizes its own buffer by the latter.
	_ = raw.Control(func(fd uintptr) {
		_ = syscall.SetsockoptInt(int(fd), syscall.SOL_SOCKET, syscall.SO_RCVBUF, 4096)
		_ = syscall.SetsockoptInt(int(fd), syscall.IPPROTO_TCP, syscall.TCP_MAXSEG, 536)
	})
	read := make(chan tlsRead, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		s := tls.Server(c, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12})
		if err := s.Handshake(); err != nil {
			read <- tlsRead{0, err}
			return
		}
		time.Sleep(time.Second)
		n, err := io.Copy(io.Discard, s) // nil at a clean end only
		read <- tlsRead{n, err}
	}()
	return ln.Addr().String(), read
}

func allRead(t *testing.T, read <-chan tlsRead, bytes int64) {
	t.Helper()
	select {
	case got := <-read:
		if got.err != nil || got.bytes != bytes {
			t.Errorf("the peer read %d of %d bytes, and then %v", got.bytes, bytes, got.err)
		}
	case <-time.After(20 * time.Second):
		t.Error("the peer never came to the end of the stream")
	}
}
