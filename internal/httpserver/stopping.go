package httpserver

import (
	"sync/atomic"
	"time"
)

// stopping says whether a server has begun to stop. What has no end of its
// own (a stream, a WebSocket, the events of topics) is told once, as the
// stop begins: stopStreams and its kin go through what is there then. A
// request that was in flight can begin one after that, so whoever begins
// one lists it first and asks here next: the flag is set before the lists
// are read, and one of the two sees it.
type stopping struct{ begun atomic.Bool }

// begin tells everything that has no end of its own.
func (s *stopping) begin() {
	s.begun.Store(true)
	stopStreams()
	stopSockets()
	stopTopics()
}

func (s *stopping) now() bool { return s.begun.Load() }

// lateStream is how long a stream that begins while the server stops may
// go on before it is refused its next piece. The request was in flight as
// the stop began, and most such answers are short: a page that flushes, a
// file. One with no end must not hold the stop for the whole grace time.
const lateStream = 5 * time.Second
