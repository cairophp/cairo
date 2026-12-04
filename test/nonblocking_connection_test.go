package test

import (
	"testing"
	"time"
)

// With perConnection: true the fibers of a thread take turns on each
// connection: 50 requests that each wait 1s on a connection of their own,
// on one thread, finish in about 1s.
func TestPerConnectionWaitsOverlapOnOwnConnections(t *testing.T) {
	s := startNonblocking(t, "connection")
	took, err := s.together(50, "/sockets/ask?secs=1&addr="+pongAfter(t), "pong")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("50 requests waiting 1s each in ext-sockets, a connection each, on one thread: %s", took.Round(time.Millisecond))
	if took > 2500*time.Millisecond {
		t.Errorf("took %s; the waits did not overlap", took.Round(time.Millisecond))
	}
}

// Tasks that share ONE connection take turns on it, so each reads its own
// answer, and the thread serves every other request meanwhile. In classic
// mode a thread serves one PHP request after the other: the second finds
// nothing left of the first.
func TestPerConnectionTasksOnOneConnectionTakeTurns(t *testing.T) {
	const want = `["re:a","re:b","re:c"]`
	peer := linesAfter(t, 100*time.Millisecond)

	s := startNonblocking(t, "connection")
	if body := s.whileWaiting(t, "/sockets/shared?addr="+peer); body != want {
		t.Errorf("three tasks on one connection: %s", body)
	}

	s = startNonblocking(t, "connection", "CAIRO_CONCURRENCY=classic")
	for i := 0; i < 3; i++ {
		body, err := s.fetch("/sockets/shared?addr=" + peer)
		if err != nil {
			t.Fatal(err)
		}
		if body != want {
			t.Errorf("classic request %d, three tasks on one connection: %s", i, body)
		}
	}
}

// A request whose deadline ends while it waits for a connection that
// another request is inside a call on never touched it: the other reads
// its own answer, and the connection serves the next request.
func TestPerConnectionDeadlineAtTheGateLeavesTheConnection(t *testing.T) {
	s := startNonblocking(t, "connection")
	addr := linesAfter(t, 400*time.Millisecond)
	ask := func(query string) said {
		t.Helper()
		body, err := s.fetch("/sockets/kept?addr=" + addr + "&" + query)
		if err != nil {
			t.Fatal(err)
		}
		var got said
		decode(t, body, &got)
		return got
	}

	first := make(chan said, 1)
	go func() { first <- ask("say=first") }()
	time.Sleep(100 * time.Millisecond) // the first request is in its read by now
	if got := ask("say=second&within=0.1"); got.Heard != "deadline" {
		t.Errorf("a request that waited 0.1s for a connection in use for 0.4s heard %q", got.Heard)
	}
	if got := <-first; got.Heard != "re:first" {
		t.Errorf("the request that was inside heard %q", got.Heard)
	}
	if got := ask("say=third"); got.Heard != "re:third" {
		t.Errorf("the next request on the connection heard %q", got.Heard)
	}
}
