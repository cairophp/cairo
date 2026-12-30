package httpserver

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/cairophp/cairo/internal/duplex"
	"github.com/cairophp/cairo/internal/middleware"
	"github.com/cairophp/cairo/internal/wire"
)

// A streamed answer: PHP sends the head and then the body in pieces, while
// its handler runs and the request's call is still open. The request's
// event is the context that the call runs under, so an operation of PHP
// finds the client it answers there (exchangeOf), and a stream that has
// begun is kept under an id, for the pieces that PHP queues with one call
// and no operation (TrySend).

type exchangeKey struct{}

// Value makes the event the context of its own call: what the request's
// context holds, and the event itself.
func (ev *event) Value(key any) any {
	if _, ok := key.(exchangeKey); ok {
		return ev
	}
	return ev.Context.Value(key)
}

// Pending is the deadline of the request's timeout while nothing watches it
// (middleware.Pending): the engine, whose context the event is, then watches
// it with a timer it keeps.
func (ev *event) Pending() (context.Context, time.Time, bool) {
	return middleware.Pending(ev.Context)
}

// exchangeOf returns the request that ctx is an operation of, when PHP may
// still reach its client: not for a route whose answers are cached, which
// several requests share.
func exchangeOf(ctx context.Context) (*event, error) {
	ev, _ := ctx.Value(exchangeKey{}).(*event)
	if ev == nil {
		return nil, errors.New("this request's client cannot be reached: its route is cached, or it is not an HTTP request")
	}
	return ev, nil
}

// writerOf is exchangeOf for an operation that writes to the client. The
// request's handler in Go returns without PHP when the client has gone, and
// its ResponseWriter is no longer to be used then: until the caller unlocks
// the event, the handler stays.
func writerOf(ctx context.Context) (*event, error) {
	ev, err := exchangeOf(ctx)
	if err != nil {
		return nil, err
	}
	ev.mu.Lock()
	if ev.ended {
		ev.mu.Unlock()
		return nil, context.Canceled
	}
	return ev, nil
}

// began is what PHP made of a request's client while its call was open,
// instead of answering the call with a response: a streamed answer, a
// WebSocket, events that Go serves. The handler in Go ends it when the call
// returns, and failed says that PHP did not end well.
type began interface {
	finish(failed bool)
}

// end is the handler saying that it is about to return: nothing begins to
// write after it. It returns what PHP began, if anything. A write of PHP's
// that is under way waits for the client, so r does not hold PHP's memory
// meanwhile.
func (ev *event) end(r *response) began {
	if !ev.mu.TryLock() {
		r.keep()
		ev.mu.Lock()
	}
	defer ev.mu.Unlock()
	ev.ended = true
	return ev.began
}

type stream struct {
	id       int64
	w        http.ResponseWriter
	rc       *http.ResponseController
	sends    *duplex.SendQueue
	stall    time.Duration // how long one write may take; 0 for no limit
	until    time.Time     // the write deadline that is set; the writer's
	stopping atomic.Bool   // the server is stopping: PHP's next piece is refused
	late     bool          // it began while the server was stopping, and has lateStream

	mu      sync.Mutex  // a deadline is set
	givenUp atomic.Bool // the client did not keep up: no write gets time any more
}

// defaultStall is how long one write to a client may take on a server with
// no write timeout: of a streamed answer, of a WebSocket's message, of a
// piece of a large answer. A client that takes nothing for that long has
// stopped reading, and would hold what is written to it for good: the
// answer's memory, and in isolated and classic mode the PHP thread that
// streams.
const defaultStall = 60 * time.Second

// stallPiece is how much of an answer has one write's time to leave: a
// large answer is not cut for a client that reads it slowly but reads.
const stallPiece = 64 << 10

// stallOf is the time one write has on a server with this write timeout.
func stallOf(writeTimeout float64) time.Duration {
	if writeTimeout > 0 {
		return wire.Seconds(writeTimeout)
	}
	return defaultStall
}

// writePaced writes the body of an answer whose head is sent. With pace, a
// body of more than a piece is written piece by piece, each within pace:
// the client that stops reading is cut, and what it held (a goroutine, a
// body that PHP lent) is free. The deadlines are those of conn, the
// client's writer, which dst is or writes to (an encoder).
func writePaced(dst io.Writer, conn http.ResponseWriter, body []byte, pace time.Duration) (int, error) {
	if pace <= 0 || len(body) <= stallPiece {
		return dst.Write(body)
	}
	rc := http.NewResponseController(conn)
	for b := body; len(b) > 0; {
		n := min(len(b), stallPiece)
		_ = rc.SetWriteDeadline(time.Now().Add(pace)) // a writer without deadlines had none to pass
		if _, err := dst.Write(b[:n]); err != nil {
			return len(body) - len(b), err
		}
		b = b[n:]
	}
	return len(body), nil
}

var (
	streams      sync.Map // int64 -> *stream
	nextStreamID atomic.Int64
)

// ErrStreamClosed is returned for a stream whose request has ended.
var ErrStreamClosed = duplex.ErrClosed

// errStopping refuses a piece as a client that has gone does.
var errStopping = errors.New("the server is stopping")

// stopStreams runs when the server begins to stop. A stream has no end of
// its own for the server to wait for, so each is refused its next piece:
// PHP's handler ends there as it does when its client leaves, what it had
// queued is still written, and the client connects again elsewhere. One that
// has begun since the stop did can be among them, and has its own time.
func stopStreams() {
	streams.Range(func(_, v any) bool {
		if st := v.(*stream); !st.late {
			st.stopping.Store(true)
		}
		return true
	})
}

// OpenStream begins the answer of the request that ctx is an operation of:
// it sends the status and the headers, and returns the id under which PHP
// sends the body. A stream lasts as long as its handler, so the server's
// write timeout (defaultStall with none) bounds each of its writes instead
// of the whole answer: a client that stops reading is dropped, and one
// that reads may stay.
//
// A stream has every status that an answer in one piece has
// (response.write): whatever net/http writes with a body after it. That
// leaves out 101, which has none, and what is no status at all.
func OpenStream(ctx context.Context, status int, header map[string][]string) (int64, error) {
	if status < 100 || status > 999 || status == http.StatusSwitchingProtocols {
		return 0, fmt.Errorf("a streamed answer cannot have status %d", status)
	}
	ev, err := writerOf(ctx)
	if err != nil {
		return 0, err
	}
	defer ev.mu.Unlock()
	if ev.began != nil {
		return 0, errors.New("the answer has already begun")
	}
	st := ev.openStream(status, header)
	ev.began = st
	st.late = ev.stops.now()
	streams.Store(st.id, st)
	if ev.stops.now() { // stopStreams leaves it alone, or may not have seen it
		time.AfterFunc(lateStream, func() { st.stopping.Store(true) })
	}
	return st.id, nil
}

// openStream sends the head of an answer whose body follows in pieces.
func (ev *event) openStream(status int, header map[string][]string) *stream {
	st := &stream{id: nextStreamID.Add(1), w: ev.w, rc: http.NewResponseController(ev.w), stall: ev.stall}
	st.sends = duplex.NewSendQueue(st.write, st.flush)
	h := ev.w.Header()
	for k, vs := range header {
		k = http.CanonicalHeaderKey(k)
		h[k] = append(h[k], vs...) // beside what middleware set, as in an answer in one piece
	}
	st.extend()
	ev.w.WriteHeader(status)
	st.flush()
	return st
}

// extend gives the next write its time, unless the client was given up.
// Setting a deadline costs more than a small write does, so the one that
// is set stays while at least 7/8 of the stall is left of it: a write has
// that much time at least, and the stall at most.
func (st *stream) extend() bool {
	if st.givenUp.Load() {
		return false
	}
	if st.stall <= 0 {
		return true
	}
	if time.Until(st.until) < st.stall-st.stall/8 {
		st.mu.Lock()
		if !st.givenUp.Load() {
			st.until = time.Now().Add(st.stall)
			_ = st.rc.SetWriteDeadline(st.until) // a writer without deadlines had none to pass
		}
		st.mu.Unlock()
	}
	return true
}

// giveUp ends the write that the client holds and lets no other begin, so
// that the queue's writer is done with w when its Close returns.
func (st *stream) giveUp() {
	st.mu.Lock()
	defer st.mu.Unlock()
	st.givenUp.Store(true)
	_ = st.rc.SetWriteDeadline(time.Now())
}

func (st *stream) write(b []byte) error {
	for len(b) > 0 {
		if !st.extend() {
			return duplex.ErrStopped
		}
		n := min(len(b), stallPiece)
		if _, err := st.w.Write(b[:n]); err != nil {
			return err
		}
		b = b[n:]
	}
	return nil
}

// flush sends what the server buffered: the queue calls it once it has
// written all it held, so pieces that PHP queued together leave together.
func (st *stream) flush() { _ = st.rc.Flush() }

// TrySend queues a piece of the body of stream id if there is room, without
// waiting; queued is false when the queue is full and the caller should use
// Send. b is kept: the caller gives it away.
func TrySend(id int64, b []byte) (queued bool, err error) {
	st, err := openStream(id)
	if err != nil {
		return false, err
	}
	return st.sends.TryPut(b)
}

// openStream returns stream id while PHP may still send on it.
func openStream(id int64) (*stream, error) {
	v, ok := streams.Load(id)
	if !ok {
		return nil, ErrStreamClosed
	}
	st := v.(*stream)
	if st.stopping.Load() {
		return nil, errStopping
	}
	return st, nil
}

// Send queues a piece of the body of stream id, waiting for room until ctx
// ends: a client that reads slowly holds its handler back there.
func Send(ctx context.Context, id int64, b []byte) error {
	st, err := openStream(id)
	if err != nil {
		return err
	}
	return st.sends.Put(ctx, b)
}

// finish ends the stream of a request whose call has returned: what PHP
// queued is written first. A handler that failed after the answer began has
// no status left to say so with, so the connection is cut and the client
// sees an answer that is not whole.
func (st *stream) finish(failed bool) {
	streams.Delete(st.id)
	if err := st.sends.Close(); err != nil || failed {
		panic(http.ErrAbortHandler)
	}
}

// Hint sends an informational response (103 Early Hints) with header to
// the client of the request that ctx is an operation of, ahead of its
// answer. The headers are the hint's alone: the answer names its own.
func Hint(ctx context.Context, status int, header map[string][]string) error {
	if status <= 101 || status > 199 {
		return fmt.Errorf("%d is not the status of a hint", status)
	}
	ev, err := writerOf(ctx)
	if err != nil {
		return err
	}
	defer ev.mu.Unlock()
	if ev.began != nil {
		return errors.New("the answer has already begun")
	}
	h := ev.w.Header()
	answers := maps.Clone(h)
	for k, vs := range header {
		h[http.CanonicalHeaderKey(k)] = vs
	}
	ev.w.WriteHeader(status)
	clear(h)
	maps.Copy(h, answers)
	return nil
}

// OpenStreamOf and HintOf are OpenStream and Hint for a head that PHP
// encoded as an answer's (decodeAnswer): from C, with no array in between.
func OpenStreamOf(ctx context.Context, head []byte) (int64, error) {
	status, header, err := decodeAnswer(head)
	if err != nil {
		return 0, err
	}
	return OpenStream(ctx, status, header)
}

func HintOf(ctx context.Context, head []byte) error {
	status, header, err := decodeAnswer(head)
	if err != nil {
		return err
	}
	return Hint(ctx, status, header)
}
