package duplex

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
)

// sink is where a queue under test writes: it keeps what was written, and
// its writes wait while hold is locked.
type sink struct {
	hold    sync.Mutex
	mu      sync.Mutex
	written []string
	fail    error // returned by every write once set
}

func (s *sink) write(msg []byte) error {
	s.hold.Lock()
	defer s.hold.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail != nil {
		return s.fail
	}
	s.written = append(s.written, string(msg))
	return nil
}

func (s *sink) all() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.written)
}

// Messages are written in the order they were queued, by puts that wait
// and puts that do not, and Close returns once all are written.
func TestSendQueueKeepsOrder(t *testing.T) {
	var s sink
	q := NewSendQueue(s.write, nil)
	var want []string
	for i := 0; i < 1000; i++ {
		msg := strconv.Itoa(i)
		want = append(want, msg)
		queued, err := q.TryPut([]byte(msg))
		if err == nil && !queued {
			err = q.Put(context.Background(), []byte(msg))
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
	if got := s.all(); !slices.Equal(got, want) {
		t.Fatalf("%d messages were written, the first %.5q", len(got), got)
	}
	if err := q.Close(); err != nil {
		t.Fatalf("a second close: %v", err)
	}
	if _, err := q.TryPut(nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("a put after the close: %v", err)
	}
}

// A writer that does not get on leaves room for sendQueue messages and the
// one it holds; a put beyond them waits until its context ends.
func TestSendQueueIsBounded(t *testing.T) {
	var s sink
	s.hold.Lock()
	q := NewSendQueue(s.write, nil)
	queued := 0
	for i := 0; i < 3*sendQueue; i++ {
		ok, err := q.TryPut([]byte{1})
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			queued++
		}
	}
	if queued < sendQueue || queued > sendQueue+1 {
		t.Fatalf("%d messages were queued, the bound is %d", queued, sendQueue)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// The writer may take one message between the puts above and this one.
	err := q.Put(ctx, []byte{1})
	if err == nil {
		err = q.Put(ctx, []byte{1})
	}
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("a put with no room and a context that ended: %v", err)
	}
	s.hold.Unlock()
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
}

// The write that fails is the last: what is queued behind it is dropped,
// and the puts and the close after it return its error.
func TestSendQueueStopsAtAFailedWrite(t *testing.T) {
	broken := errors.New("the client went away")
	var s sink
	s.hold.Lock()
	q := NewSendQueue(s.write, nil)
	for i := 0; i < 10; i++ {
		if _, err := q.TryPut([]byte{1}); err != nil {
			t.Fatal(err)
		}
	}
	s.mu.Lock()
	s.fail = broken
	s.mu.Unlock()
	s.hold.Unlock()
	if err := q.Close(); !errors.Is(err, broken) {
		t.Fatalf("the close returned %v", err)
	}
	if got := s.all(); len(got) != 0 {
		t.Fatalf("%d messages were written after the write that failed", len(got))
	}

	q = NewSendQueue(s.write, nil)
	if err := q.Put(context.Background(), []byte{1}); err != nil {
		t.Fatal(err)
	}
	until(t, "the write has failed", func() bool { return q.Err() != nil })
	if _, err := q.TryPut([]byte{1}); !errors.Is(err, broken) {
		t.Fatalf("a put after the write that failed: %v", err)
	}
	if err := q.Put(context.Background(), []byte{1}); !errors.Is(err, broken) {
		t.Fatalf("a waiting put after the write that failed: %v", err)
	}
	_ = q.Close()
}

// The writer says when it has caught up: once for messages that were queued
// together, and not after a write that failed.
func TestSendQueueTellsWhenIdle(t *testing.T) {
	var s sink
	var idle atomic.Int32
	s.hold.Lock()
	q := NewSendQueue(s.write, func() { idle.Add(1) })
	for i := 0; i < 10; i++ {
		if _, err := q.TryPut([]byte{1}); err != nil {
			t.Fatal(err)
		}
	}
	s.hold.Unlock()
	if err := q.Close(); err != nil {
		t.Fatal(err)
	}
	if n := idle.Load(); n < 1 || n > 2 {
		t.Fatalf("idle was called %d times for 10 messages queued behind a held writer", n)
	}
}

// fill queues messages behind a held writer until there is no room.
func fill(t *testing.T, q *SendQueue) (queued int) {
	t.Helper()
	for i := 0; i < 3*sendQueue; i++ {
		ok, err := q.TryPut([]byte{1})
		if err != nil {
			t.Fatal(err)
		}
		if ok {
			queued++
		}
	}
	return queued
}

// A client that does not read holds back what is written to it and nothing
// else: a put that waits for room leaves when the queue is closed, the
// close waits for the writer alone, and a put meanwhile does not wait.
func TestSendQueueWaitsHoldNoLock(t *testing.T) {
	var s sink
	s.hold.Lock()
	q := NewSendQueue(s.write, nil)
	queued := fill(t, q)
	put := make(chan error, 1)
	var more atomic.Int32 // the writer may take one message after fill
	go func() {
		for {
			if err := q.Put(context.Background(), []byte{1}); err != nil {
				put <- err
				return
			}
			more.Add(1)
		}
	}()
	closed := make(chan error, 1)
	go func() { closed <- q.Close() }()
	// Whether the put found the queue full or already closed.
	if err := <-put; !errors.Is(err, ErrClosed) {
		t.Fatalf("the put that waited when the queue was closed: %v", err)
	}
	if _, err := q.TryPut([]byte{1}); !errors.Is(err, ErrClosed) {
		t.Fatalf("a put while the close waits for the writer: %v", err)
	}
	select {
	case err := <-closed:
		t.Fatalf("the close returned before the writer had written: %v", err)
	default:
	}
	s.hold.Unlock()
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if got, want := len(s.all()), queued+int(more.Load()); got != want {
		t.Fatalf("%d of the %d queued messages were written", got, want)
	}
}

// Stop gives up a client whose write cannot be ended: the close and the
// puts return at once, and nothing more is written.
func TestSendQueueStop(t *testing.T) {
	var s sink
	s.hold.Lock()
	q := NewSendQueue(s.write, nil)
	fill(t, q)
	put := make(chan error, 1)
	go func() {
		for {
			if err := q.Put(context.Background(), []byte{1}); err != nil {
				put <- err
				return
			}
		}
	}()
	closed := make(chan error, 1)
	go func() { closed <- q.Close() }()
	q.Stop()
	q.Stop()
	for _, got := range []chan error{put, closed} {
		if err := <-got; !errors.Is(err, ErrStopped) && !errors.Is(err, ErrClosed) {
			t.Fatalf("after Stop: %v", err)
		}
	}
	if err := q.Close(); !errors.Is(err, ErrStopped) {
		t.Fatalf("a close after Stop: %v", err)
	}
	s.hold.Unlock()
	until(t, "the writer has ended", func() bool {
		select {
		case <-q.done:
			return true
		default:
			return false
		}
	})
	if got := len(s.all()); got > 1 {
		t.Fatalf("%d messages were written after Stop, at most the one in the writer's hand may be", got)
	}
}
