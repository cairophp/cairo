package httpserver

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"log/slog"
	"math/rand/v2"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// loan is a body that a test lends as the engine lends PHP's: whoever reads
// it after it was given back reads other bytes, as in memory that was freed.
type loan struct {
	body    []byte
	release func()
}

func (l *loan) Release() {
	if l.release != nil {
		clear(l.body)
		l.release()
		l.release = nil
	}
}

func (l *loan) Keep(from int) []byte {
	kept := bytes.Clone(l.body[from:])
	l.Release()
	return kept
}

// lender answers with bodies of the size a request asks for, and counts
// those that PHP waits for.
type lender struct{ out atomic.Int64 }

func (p *lender) DispatchLent(_ context.Context, ev wire.Event) ([]byte, []byte, wire.Lent, error) {
	var size, seed int
	if _, err := fmt.Sscanf(ev.(*event).query, "n=%d&s=%d", &size, &seed); err != nil {
		return nil, nil, nil, err
	}
	p.out.Add(1)
	body := lentBytes(size, seed)
	return wire.AppendHeader(wire.AppendInt(nil, 200), nil), body, &loan{body, func() { p.out.Add(-1) }}, nil
}

func lentBytes(size, seed int) []byte {
	b := make([]byte, size)
	_, _ = rand.NewChaCha8([32]byte{byte(seed), byte(seed >> 8), 1}).Read(b)
	for i := range b {
		b[i] |= 1 // no byte is what a body that was given back has
	}
	return b
}

// serveLent serves php as a declared server does and returns its address.
func serveLent(t *testing.T, php Dispatcher, decl Declaration) string {
	t.Helper()
	decl.Listen = "127.0.0.1:0"
	decl.Routes = []Route{{ID: 1, Method: "GET", Path: "/"}}
	s, err := New(decl, php, slog.New(slog.DiscardHandler), nil)
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.srv.Serve(s.ln) }()
	t.Cleanup(func() { _ = s.srv.Close() })
	return s.ln.Addr().String()
}

// Clients of every speed on connections that they use again: each gets its
// own bytes, some leave in the middle of an answer, and none of them has PHP
// wait for its body.
func TestLentBodiesToClientsOfEverySpeed(t *testing.T) {
	php := &lender{}
	addr := serveLent(t, php, Declaration{})
	var wg sync.WaitGroup
	for client := range 24 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rnd := rand.New(rand.NewPCG(uint64(client), 7))
			for range 6 {
				if err := lentClient(addr, rnd); err != nil {
					t.Errorf("client %d: %v", client, err)
					return
				}
			}
		}()
	}
	wg.Wait()
	for deadline := time.Now().Add(5 * time.Second); php.out.Load() != 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d bodies were never given back", php.out.Load())
		}
	}
}

// lentClient asks for a few bodies on one connection, and leaves in the
// middle of one now and then.
func lentClient(addr string, rnd *rand.Rand) error {
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
	if rnd.IntN(2) == 0 {
		_ = conn.(*net.TCPConn).SetReadBuffer(64 << 10)
	}
	in := bufio.NewReader(conn)
	for range 4 {
		size, seed := 1+rnd.IntN(8<<rnd.IntN(18)), rnd.IntN(1<<16)
		method := []string{"GET", "GET", "GET", "HEAD"}[rnd.IntN(4)]
		fmt.Fprintf(conn, "%s /?n=%d&s=%d HTTP/1.1\r\nHost: x\r\n\r\n", method, size, seed)
		if rnd.IntN(3) == 0 {
			time.Sleep(time.Duration(rnd.IntN(20)) * time.Millisecond)
		}
		resp, err := http.ReadResponse(in, &http.Request{Method: method})
		if err != nil {
			return err
		}
		if rnd.IntN(8) == 0 {
			_, _ = io.CopyN(io.Discard, resp.Body, int64(rnd.IntN(size)))
			return nil
		}
		got, err := io.ReadAll(resp.Body)
		if err != nil {
			return err
		}
		if want := lentBytes(size, seed); method == "GET" && !bytes.Equal(got, want) {
			return fmt.Errorf("asked for %d bytes, got %d or other ones", size, len(got))
		}
	}
	return nil
}

// A client that takes nothing: PHP has its memory back at once, not once the
// client was given up. With each of the ways an answer leaves a server.
func TestPHPHasItsBodyBackBeforeAClientReads(t *testing.T) {
	for name, decl := range map[string]Declaration{
		"no write timeout": {},
		"a write timeout":  {WriteTimeout: 60},
		"compressing":      {Compress: &Compression{}},
	} {
		t.Run(name, func(t *testing.T) {
			back := make(chan struct{})
			addr := serveLent(t, phpFunc(func(context.Context) ([]byte, func()) {
				return make([]byte, 64<<20), func() { close(back) }
			}), decl)
			request(t, addr, "GET / HTTP/1.1\r\nHost: x\r\nAccept-Encoding: br\r\n\r\n")
			soon(t, "the body to be given back", back)
		})
	}
}
