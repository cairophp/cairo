package adminserver

import "sync"

const (
	keptLines   = 1000     // what GET /v1/logs starts with
	maxLine     = 64 << 10 // a longer line is cut there
	maxFollow   = 16       // clients that follow at once
	followQueue = 256      // lines a follower may be behind before it is dropped
)

// Logs keeps the last lines the server logged, for GET /v1/logs, and hands
// each new one to the clients that follow. It is an io.Writer for the
// server's log handler, which writes a record in one Write. A client that
// does not keep up is dropped rather than waited for: logging must never
// wait for a reader.
type Logs struct {
	mu        sync.Mutex
	ring      [][]byte
	next      int
	followers map[chan []byte]struct{}
}

// NewLogs is an empty log.
func NewLogs() *Logs {
	return &Logs{ring: make([][]byte, 0, keptLines), followers: map[chan []byte]struct{}{}}
}

func (l *Logs) Write(p []byte) (int, error) {
	line := append([]byte(nil), p[:min(len(p), maxLine)]...)
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.ring) < keptLines {
		l.ring = append(l.ring, line)
	} else {
		l.ring[l.next] = line
		l.next = (l.next + 1) % keptLines
	}
	for ch := range l.followers {
		select {
		case ch <- line:
		default:
			delete(l.followers, ch)
			close(ch)
		}
	}
	return len(p), nil
}

// recent is the kept lines, oldest first.
func (l *Logs) recent() [][]byte {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append(append([][]byte(nil), l.ring[l.next:]...), l.ring[:l.next]...)
}

// follow is the kept lines and a channel of the new ones, which is closed
// when the client falls behind; stop ends it. ok is false when as many
// clients follow already as may.
func (l *Logs) follow() (recent [][]byte, lines <-chan []byte, stop func(), ok bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.followers) >= maxFollow {
		return nil, nil, nil, false
	}
	ch := make(chan []byte, followQueue)
	l.followers[ch] = struct{}{}
	recent = append(append([][]byte(nil), l.ring[l.next:]...), l.ring[:l.next]...)
	stop = func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		if _, ok := l.followers[ch]; ok {
			delete(l.followers, ch)
			close(ch)
		}
	}
	return recent, ch, stop, true
}
