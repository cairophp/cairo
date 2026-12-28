package core

import (
	"bytes"
	"context"
	"errors"
	"sync"

	"github.com/cairophp/cairo/internal/wire"
)

// Cairo\Channel by a name: one channel for every PHP thread, on a channel
// of Go's. A value is the bytes PHP sent (as a shared map's), which Go
// hands on and never reads. A send or a receive that can go at once is a
// step on the calling PHP thread (goShared); one that must wait is an
// operation, so its goroutine waits and only the fiber is suspended.
//
// A value counts against the shared values' memory from when it is sent
// until it is received, also while its sender waits.
type sharedChan struct {
	values chan []byte
	shut   chan struct{} // closed by close(): Go's own close would panic a sender that waits
	once   sync.Once
}

var channels sharedTable[sharedChan]

// mostCapacity is the most places a shared channel may have: Go makes the
// room for all of them at once.
const mostCapacity = 1 << 16

// What goShared is asked to do on a channel, numbered after a map's steps,
// and what became of a send or a receive. Keep in sync with
// Cairo\Internal\SharedChannel (php/shared.php).
const (
	chanTryRecv = 16 + iota
	chanTrySend
	chanClose
	chanClosed
	chanCount

	chanWent  = 0 // a value went
	chanWaits = 1 // nothing can go now
	chanShut  = 2 // the channel is closed
	chanEnded = 3 // the caller's context ended first
)

func newSharedChan(capacity int) *sharedChan {
	return &sharedChan{values: make(chan []byte, capacity), shut: make(chan struct{})}
}

func (c *sharedChan) closed() bool {
	select {
	case <-c.shut:
		return true
	default:
		return false
	}
}

func (c *sharedChan) close() { c.once.Do(func() { close(c.shut) }) }

// left is a value that left the channel: its room is free again.
func left(value []byte) []byte {
	sharedTake(-(len(value) + entryOverhead))
	return value
}

// tryRecv receives if a value is there or a sender waits.
func (c *sharedChan) tryRecv() ([]byte, int) {
	select {
	case value := <-c.values:
		return left(value), chanWent
	default:
	}
	if !c.closed() {
		return nil, chanWaits
	}
	return c.drain()
}

// drain is a receive from a channel that is closed: what was sent before
// the close is still received.
func (c *sharedChan) drain() ([]byte, int) {
	select {
	case value := <-c.values:
		return left(value), chanWent
	default:
		return nil, chanShut
	}
}

// recv waits for a value, the channel's close or the end of ctx.
func (c *sharedChan) recv(ctx context.Context) ([]byte, int) {
	select {
	case value := <-c.values:
		return left(value), chanWent
	case <-c.shut:
		return c.drain()
	case <-ctx.Done():
		return nil, chanEnded
	}
}

// trySend sends value, the caller's bytes, if a receiver waits or there is
// room. status is a map's: the value is too large, or the shared values
// have no room for it.
func (c *sharedChan) trySend(value []byte) (state, status int) {
	if c.closed() {
		return chanShut, mapDone
	}
	size, status := reserve("", value)
	if status != mapDone {
		return chanWaits, status
	}
	select {
	case c.values <- bytes.Clone(value):
		return chanWent, mapDone
	default:
		sharedTake(-size)
		return chanWaits, mapDone
	}
}

// send waits until value, which is the channel's from now on, is taken or
// has a place, the channel is closed or ctx ends.
func (c *sharedChan) send(ctx context.Context, value []byte) (state, status int) {
	if c.closed() {
		return chanShut, mapDone
	}
	size, status := reserve("", value)
	if status != mapDone {
		return chanWaits, status
	}
	select {
	case c.values <- value:
		return chanWent, mapDone
	case <-c.shut:
		sharedTake(-size)
		return chanShut, mapDone
	case <-ctx.Done():
		sharedTake(-size)
		return chanEnded, mapDone
	}
}

// do is one step on the channel that does not wait. What a receive or a
// send answers: a list of the value or true when it went, false for a
// closed channel, null when it would have to wait.
func (c *sharedChan) do(out []byte, what int, value []byte) ([]byte, int) {
	switch what {
	case chanTryRecv:
		got, state := c.tryRecv()
		if state == chanWent {
			return append(wire.AppendList(out, 1), got...), mapDone
		}
		return went(out, state), mapDone
	case chanTrySend:
		if len(value) == 0 {
			return out, mapUnknown
		}
		state, status := c.trySend(value)
		if status != mapDone {
			return out, status
		}
		return went(out, state), mapDone
	case chanClose:
		c.close()
		return wire.AppendNull(out), mapDone
	case chanClosed:
		return wire.AppendBool(out, c.closed()), mapDone
	case chanCount:
		return wire.AppendInt(out, int64(len(c.values))), mapDone
	}
	return out, mapUnknown
}

// went appends what a send or a receive that took no value answers.
func went(out []byte, state int) []byte {
	switch state {
	case chanWent:
		return wire.AppendBool(out, true)
	case chanShut:
		return wire.AppendBool(out, false)
	}
	return wire.AppendNull(out)
}

// sharedStep is one step on map id, on channel id for a channel's step, or
// on the Once of lock id for a Once's.
func sharedStep(out []byte, what, id int, key string, a, b []byte) ([]byte, int) {
	if what >= onceLoad {
		l, err := locks[lockOnce].at(id)
		if err != nil {
			return out, mapUnknown
		}
		return l.once(out, what, a)
	}
	if what >= chanTryRecv {
		c, err := channels.at(id)
		if err != nil {
			return out, mapUnknown
		}
		return c.do(out, what, a)
	}
	m, err := maps.at(id)
	if err != nil {
		return out, mapUnknown
	}
	return m.do(out, what, key, a, b)
}

// received is what an operation that waited for a value answers: a list
// of the value, false for a closed channel, or the context's error.
func received(ctx context.Context, value []byte, state int) (any, string) {
	switch state {
	case chanWent:
		return []wire.Raw{value}, ""
	case chanShut:
		return false, ""
	}
	return nil, CtxError(ctx)
}

// sent is what an operation that waited to send answers: true, false for
// a closed channel, the limit that was in the way, or the context's error.
func sent(ctx context.Context, state, status int) (any, string) {
	switch {
	case status == mapTooLarge:
		return limited("value"), ""
	case status != mapDone:
		return limited("memory"), ""
	case state == chanEnded:
		return nil, CtxError(ctx)
	}
	return state == chanWent, ""
}

// waits registers an operation that waits on a channel. A fiber's keeps
// what it did whatever became of its context meanwhile (a FiberOp): the
// result of a plain operation is dropped when its context has ended, and a
// value that was taken off the channel would be gone with it. A thread
// that waits itself (a script's one fiber, an offload job) asks with a
// context that never ends.
func waits(name string, fn FiberOp) {
	ops[name] = &handler{name: name, fiber: fn, plain: func(ctx context.Context, payload []byte) (any, error) {
		res, failed := fn(ctx, payload)
		if failed != "" {
			return nil, errors.New(failed)
		}
		return res, nil
	}}
}

func init() {
	// The first thread to ask for a name sets the capacity; another that
	// asks with a different one is told which it is.
	RegisterOp("sync.chan.named", func(_ context.Context, payload []byte) (any, error) {
		var in struct {
			Name     string `json:"name"`
			Capacity int    `json:"capacity"`
		}
		if err := wire.Unmarshal(payload, &in); err != nil {
			return nil, err
		}
		if in.Capacity < 0 || in.Capacity > mostCapacity {
			return nil, errors.New("a shared channel's capacity is out of range")
		}
		id, limit := channels.named(in.Name, func() *sharedChan { return newSharedChan(in.Capacity) })
		if limit != "" {
			return limited(limit), nil
		}
		if c, _ := channels.at(id); cap(c.values) != in.Capacity {
			return map[string]any{"capacity": cap(c.values)}, nil
		}
		return id, nil
	})
	waits("sync.chan.recv", func(ctx context.Context, payload []byte) (any, string) {
		var in struct {
			ID int `json:"id"`
		}
		if err := wire.Unmarshal(payload, &in); err != nil {
			return nil, err.Error()
		}
		c, err := channels.at(in.ID)
		if err != nil {
			return nil, err.Error()
		}
		value, state := c.recv(ctx)
		return received(ctx, value, state)
	})
	waits("sync.chan.send", func(ctx context.Context, payload []byte) (any, string) {
		var in struct {
			ID    int      `json:"id"`
			Value wire.Raw `json:"value"`
		}
		if err := wire.Unmarshal(payload, &in); err != nil {
			return nil, err.Error()
		}
		c, err := channels.at(in.ID)
		if err != nil || len(in.Value) == 0 {
			return nil, errSharedID.Error()
		}
		// The payload is gone after the call: the channel keeps a copy.
		state, status := c.send(ctx, bytes.Clone(in.Value))
		return sent(ctx, state, status)
	})
}
