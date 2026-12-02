// Package duplex has the two ends of a stream as PHP has them, whatever
// carries the stream: what PHP sends waits in a SendQueue for the one
// goroutine that writes, and what the other side sends is read ahead of PHP
// by a ReadAhead.
package duplex

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
)

// ErrClosed is returned for a stream whose owner has closed it.
var ErrClosed = errors.New("the stream has ended")

// SendQueue writes what PHP sends on a stream, in order and on one
// goroutine, so that PHP can queue a message without waiting for it to be
// written. The first write that fails stops the writing, and every put
// after it returns that error.
//
// No lock is held while anything waits: a put that waits for room, a close
// that waits for the writer and a writer that waits for its client each
// wait alone, so a client that does not read holds back only what is
// written to it.
type SendQueue struct {
	write func([]byte) error
	idle  func() // after a write that left nothing queued, when not nil

	startOnce sync.Once
	mu        sync.RWMutex // closed: held by a put that does not wait, and while one that waits counts itself
	closed    bool
	puts      sync.WaitGroup // the puts that wait for room
	out       chan []byte    // encoded messages
	closing   chan struct{}  // closed by Close: the writer writes what is queued and ends
	stopped   chan struct{}  // closed by Stop: the writer ends after the write it is in
	stopOnce  sync.Once
	done      chan struct{}
	err       atomic.Pointer[error]
}

// sendQueue is how many messages may wait for the writer; a put beyond it
// waits in the fiber's Go operation (Put) until there is room.
const sendQueue = 64

// ErrStopped is the error of a queue whose owner gave its client up.
var ErrStopped = errors.New("the stream was cut")

// NewSendQueue returns a queue that writes each message with write. With
// idle, it calls that once it has written all that was queued: where a
// buffered writer is flushed, so that messages queued together cost one
// flush.
func NewSendQueue(write func([]byte) error, idle func()) *SendQueue {
	return &SendQueue{write: write, idle: idle, closing: make(chan struct{}), stopped: make(chan struct{})}
}

func (q *SendQueue) writer() {
	defer close(q.done)
	for {
		select {
		case m := <-q.out: // what is queued, before it looks for an end
			q.send(m)
			continue
		default:
		}
		select {
		case m := <-q.out:
			q.send(m)
		case <-q.stopped:
			return
		case <-q.closing:
			// A put that waited when the queue was closed has queued its
			// message or has left once this returns.
			q.puts.Wait()
			for {
				select {
				case m := <-q.out:
					q.send(m)
				default:
					return
				}
			}
		}
	}
}

func (q *SendQueue) send(m []byte) {
	if q.err.Load() != nil {
		return // the other side is gone or the stream broke
	}
	if err := q.write(m); err != nil {
		q.err.CompareAndSwap(nil, &err)
		return
	}
	if q.idle != nil && len(q.out) == 0 {
		q.idle()
	}
}

// Err is the error of the write that failed, if one has.
func (q *SendQueue) Err() error {
	if err := q.err.Load(); err != nil {
		return *err
	}
	return nil
}

// open begins a put, with the lock that keeps a close out: the caller
// unlocks it. A queue that is closed or broken has none.
func (q *SendQueue) open() error {
	if err := q.Err(); err != nil {
		return err
	}
	q.mu.RLock()
	if q.closed {
		q.mu.RUnlock()
		return ErrClosed
	}
	q.startOnce.Do(func() {
		q.out = make(chan []byte, sendQueue)
		q.done = make(chan struct{})
		go q.writer()
	})
	return nil
}

// TryPut queues msg if there is room, without waiting; queued is false when
// the queue is full and the caller should use Put.
func (q *SendQueue) TryPut(msg []byte) (queued bool, err error) {
	if err := q.open(); err != nil {
		return false, err
	}
	defer q.mu.RUnlock()
	select {
	case q.out <- msg:
		return true, nil
	default:
		return false, nil
	}
}

// Put queues msg, waiting for room until ctx ends (its error is then ctx's)
// or the queue is closed. It waits without the lock, counted among the
// puts: a close goes on, and its writer waits until this has queued its
// message or left.
func (q *SendQueue) Put(ctx context.Context, msg []byte) error {
	if err := q.open(); err != nil {
		return err
	}
	q.puts.Add(1)
	q.mu.RUnlock()
	defer q.puts.Done()
	select {
	case q.out <- msg:
		return nil
	case <-q.closing:
		return ErrClosed
	case <-q.stopped:
		return q.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close ends the queue and waits until what was queued is written, or the
// queue is stopped. It returns the error of the write that failed, if one
// has.
func (q *SendQueue) Close() error {
	q.mu.Lock()
	first := !q.closed
	q.closed = true
	q.mu.Unlock()
	if first {
		close(q.closing)
	}
	if q.done != nil {
		select {
		case <-q.done:
		case <-q.stopped:
		}
	}
	return q.Err()
}

// Stop gives the client up: nothing more is written, what is queued is
// dropped, and a Put or a Close that waits returns with ErrStopped. The
// write that the writer is in goes on until its owner ends it: for one
// that only ends with the stream itself.
func (q *SendQueue) Stop() {
	q.stopOnce.Do(func() {
		q.err.CompareAndSwap(nil, &ErrStopped)
		close(q.stopped)
	})
}
