package httpserver

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// namer answers with a large body that it lends and with the name of a file
// that the server is to send in the body's place.
type namer struct {
	file string
	back chan struct{}
}

func (p *namer) DispatchLent(context.Context, wire.Event) ([]byte, []byte, wire.Lent, error) {
	head := wire.AppendHeader(wire.AppendInt(nil, 200), http.Header{"X-Sendfile": {p.file}})
	return head, lentBytes(4*lentMin, 1), &loan{make([]byte, 1), func() { p.back <- struct{}{} }}, nil
}

// An answer that names a file and has a large body too: the client gets the
// file behind its head, whole or in parts, and the next answer behind the
// file.
func TestAFileInPlaceOfALentBody(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, size := range []int{11, 4000, 300_000} {
		file := lentBytes(size, size)
		php := &namer{filepath.Join(dir, fmt.Sprint(size)), make(chan struct{}, 8)}
		if err := os.WriteFile(php.file, file, 0o600); err != nil {
			t.Fatal(err)
		}
		conn := request(t, serveLent(t, php, Declaration{Sendfile: []SentDir{{Dir: dir}}}), "")
		in := bufio.NewReader(conn)
		for _, ask := range []struct {
			method, part string
			want         []byte
		}{{"GET", "", file}, {"HEAD", "", nil}, {"GET", "Range: bytes=5-\r\n", file[5:]}, {"GET", "", file}} {
			fmt.Fprintf(conn, "%s / HTTP/1.1\r\nHost: x\r\n%s\r\n", ask.method, ask.part)
			_ = conn.SetReadDeadline(time.Now().Add(10 * time.Second))
			resp, err := http.ReadResponse(in, &http.Request{Method: ask.method})
			if err != nil {
				t.Fatalf("a file of %d bytes, %s %q: no answer: %v", size, ask.method, ask.part, err)
			}
			if got, err := io.ReadAll(resp.Body); err != nil || !bytes.Equal(got, ask.want) {
				t.Fatalf("a file of %d bytes, %s %q: got %d bytes (%v), or other ones", size, ask.method, ask.part, len(got), err)
			}
			soon(t, "PHP's body to be given back", php.back)
		}
	}
}

// PHP has its body back before the file goes out, however slowly the client
// takes the file.
func TestPHPHasItsBodyBackBeforeAFileIsRead(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	php := &namer{filepath.Join(dir, "large"), make(chan struct{}, 1)}
	if err := os.WriteFile(php.file, make([]byte, 64<<20), 0o600); err != nil {
		t.Fatal(err)
	}
	request(t, serveLent(t, php, Declaration{Sendfile: []SentDir{{Dir: dir}}}), "GET / HTTP/1.1\r\nHost: x\r\n\r\n")
	soon(t, "PHP's body to be given back", php.back)
}

// What was held back and could not be written ends the connection: another
// answer would begin in the middle of it.
func TestAHeadThatCannotBeWrittenEndsTheConnection(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	request(t, ln.Addr().String(), "")
	tcp, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	c := &lentConn{TCPConn: tcp.(*net.TCPConn)}
	defer c.Close()
	c.lend(&response{body: lentBytes(lentMin, 1), lent: &loan{}}, 0)
	if _, err := c.Write([]byte("HTTP/1.1 200 OK\r\n\r\n")); err != nil {
		t.Fatal(err)
	}
	_ = c.SetWriteDeadline(time.Now().Add(-time.Second))
	c.settle()
	_ = c.SetWriteDeadline(time.Time{})
	if _, err := c.Write([]byte("HTTP/1.1 200 OK\r\n\r\n")); !errors.Is(err, net.ErrClosed) {
		t.Errorf("the connection took another answer behind a head that was not written: %v", err)
	}
}
