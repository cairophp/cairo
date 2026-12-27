package test

import (
	"net"
	"testing"
	"time"
)

// A destructor that PHP's collector runs can wait, as one that runs at an
// unset() can. Before PHP 8.4 the collector lets no fiber switch meanwhile,
// so there the wait is the thread's, and it ends at the deadline of the
// context all the same.
func TestADestructorThatTheCollectorRunsCanWait(t *testing.T) {
	s := serveOnOneThread(t, "testdata/collected-waits/server.php")

	// A peer that answers a connection after 30 ms.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				time.Sleep(30 * time.Millisecond)
				conn.Write([]byte("hello"))
			}()
		}
	}()

	for _, c := range []struct{ path, want string }{
		{"/collect?kind=sleep", "slept"},
		{"/collect?kind=stream&peer=" + ln.Addr().String(), `read "hello"`},
		{"/collect?kind=pipe", `read "late"`},
		{"/collect?kind=pair", "read false"},
		{"/collect?kind=name", "found 127.0.0.1"},
	} {
		body, err := s.fetch(c.path)
		if err != nil {
			t.Fatal(err)
		}
		if body != c.want {
			t.Errorf("%s answered %q, want %q", c.path, body, c.want)
		}
	}

	began := time.Now()
	body, err := s.fetch("/collect/short?kind=long")
	if err != nil {
		t.Fatal(err)
	}
	if want := `Cairo\Context\DeadlineExceeded`; body != want {
		t.Errorf("a sleep past the context's deadline answered %q, want %q", body, want)
	}
	if took := time.Since(began); took > 5*time.Second {
		t.Errorf("a sleep of 30 s under a context of 0.1 s took %s", took.Round(time.Millisecond))
	}
}

// The same for a call of a listed extension that takes turns, while another
// fiber is inside the extension: where the collector lets no fiber wait for
// its turn, the call is made past the gate.
func TestAListedCallInACollectedDestructor(t *testing.T) {
	s := serveOnOneThread(t, "testdata/waits-ext/server.php", waitsExtension(t)...)
	body, err := s.fetch("/collected")
	if err != nil {
		t.Fatal(err)
	}
	if body != "waited" {
		t.Errorf("/collected answered %q, want the destructor's call made", body)
	}
}
