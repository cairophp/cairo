package core

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// Every value that was sent is received once, whatever senders, receivers
// and waits that give up do to one channel at once, and the room the values
// took is back when the channel is empty.
func TestSharedChannelLosesNoValue(t *testing.T) {
	for _, capacity := range []int{0, 1, 16} {
		t.Run(fmt.Sprint("capacity ", capacity), func(t *testing.T) {
			before := sharedUsed.Load()
			c := newSharedChan(capacity)
			const senders, each = 8, 500
			var sent, got atomic.Int64
			var sending, receiving sync.WaitGroup
			for w := 0; w < senders; w++ {
				sending.Add(1)
				go func() {
					defer sending.Done()
					for i := 0; i < each; i++ {
						value := []byte(fmt.Sprint("value ", w, " ", i))
						for {
							if state, _ := c.trySend(value); state == chanWent {
								break
							}
							// A wait that gives up after a moment took nothing.
							ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i%3)*50*time.Microsecond)
							state, status := c.send(ctx, value)
							cancel()
							if status != mapDone {
								t.Errorf("send: status %d", status)
							}
							if state == chanWent {
								break
							}
						}
						sent.Add(1)
					}
				}()
			}
			for w := 0; w < 4; w++ {
				receiving.Add(1)
				go func() {
					defer receiving.Done()
					for i := 0; ; i++ {
						value, state := c.tryRecv()
						if state == chanWaits {
							ctx, cancel := context.WithTimeout(context.Background(), time.Duration(i%3)*50*time.Microsecond)
							value, state = c.recv(ctx)
							cancel()
						}
						switch state {
						case chanWent:
							if len(value) == 0 {
								t.Error("an empty value was received")
							}
							got.Add(1)
						case chanShut:
							return
						}
					}
				}()
			}
			sending.Wait()
			c.close()
			receiving.Wait()
			if sent.Load() != senders*each || got.Load() != sent.Load() {
				t.Errorf("%d values were sent and %d received, of %d", sent.Load(), got.Load(), senders*each)
			}
			if used := sharedUsed.Load() - before; used != 0 {
				t.Errorf("%d bytes are still counted for an empty channel", used)
			}
		})
	}
}

// One sender's values arrive in the order they were sent, a closed channel
// still gives what it holds, and then says that it is closed.
func TestSharedChannelKeepsOrderAndDrains(t *testing.T) {
	before := sharedUsed.Load()
	c := newSharedChan(4)
	for i := 0; i < 4; i++ {
		if state, status := c.trySend([]byte{byte('a' + i)}); state != chanWent || status != mapDone {
			t.Fatalf("send %d: state %d, status %d", i, state, status)
		}
	}
	if state, _ := c.trySend([]byte("e")); state != chanWaits {
		t.Errorf("a send to a full channel: state %d", state)
	}
	if out, _ := c.do(nil, chanCount, nil); string(out) != string(wire.AppendInt(nil, 4)) {
		t.Errorf("count: %q", out)
	}
	c.close()
	c.close()
	if state, _ := c.trySend([]byte("e")); state != chanShut {
		t.Errorf("a send to a closed channel: state %d", state)
	}
	if state, _ := c.send(context.Background(), []byte("e")); state != chanShut {
		t.Errorf("a waiting send to a closed channel: state %d", state)
	}
	for i := 0; i < 4; i++ {
		value, state := c.recv(context.Background())
		if state != chanWent || string(value) != string(rune('a'+i)) {
			t.Errorf("value %d of a closed channel: %q, state %d", i, value, state)
		}
	}
	if _, state := c.recv(context.Background()); state != chanShut {
		t.Errorf("a receive from a closed, empty channel: state %d", state)
	}
	if _, state := c.tryRecv(); state != chanShut {
		t.Errorf("a try of a closed, empty channel: state %d", state)
	}
	if used := sharedUsed.Load() - before; used != 0 {
		t.Errorf("%d bytes are still counted", used)
	}
}

// A value that a send says it sent is received, also when the channel is
// closed in the same moment, and a value that did not go is not counted.
func TestSharedChannelReceivesWhatWentBesideAClose(t *testing.T) {
	before := sharedUsed.Load()
	sends := map[string]func(c *sharedChan) int{
		"try":  func(c *sharedChan) int { state, _ := c.trySend([]byte("v")); return state },
		"wait": func(c *sharedChan) int { state, _ := c.send(context.Background(), []byte("v")); return state },
	}
	for how, send := range sends {
		lost := 0
		for round := 0; round < 50000; round++ {
			c := newSharedChan(2)
			var went, got atomic.Int64
			var all sync.WaitGroup
			all.Add(3)
			go func() {
				defer all.Done()
				for i := 0; i < 3; i++ {
					if send(c) == chanWent {
						went.Add(1)
					}
				}
			}()
			go func() { defer all.Done(); c.close() }()
			go func() {
				defer all.Done()
				for {
					if _, state := c.recv(context.Background()); state != chanWent {
						return
					}
					got.Add(1)
				}
			}()
			all.Wait()
			if went.Load() != got.Load() {
				lost++
			}
		}
		if lost != 0 {
			t.Errorf("%s: in %d of 50000 rounds a value went and nobody received it", how, lost)
		}
	}
	if used := sharedUsed.Load() - before; used != 0 {
		t.Errorf("%d bytes are still counted", used)
	}
}

// A value has its limit on a channel as in a map, a refused send took no
// room, and a step that names no channel or brings no value is no step.
func TestSharedChannelIsBounded(t *testing.T) {
	before := sharedUsed.Load()
	c := newSharedChan(1)
	big := make([]byte, sharedEntry.Load())
	if _, status := c.trySend(big); status != mapTooLarge {
		t.Errorf("a value past the limit: status %d", status)
	}
	if _, status := c.send(context.Background(), big); status != mapTooLarge {
		t.Errorf("a waiting send of a value past the limit: status %d", status)
	}
	if _, status := c.do(nil, chanTrySend, nil); status != mapUnknown {
		t.Errorf("a send of no value: status %d", status)
	}
	if _, status := c.do(nil, chanCount+1, nil); status != mapUnknown {
		t.Errorf("a step past the last: status %d", status)
	}
	for _, id := range []int{-1, 1 << 30} {
		if _, status := sharedStep(nil, chanTryRecv, id, "", nil, nil); status != mapUnknown {
			t.Errorf("channel %d: status %d", id, status)
		}
	}
	if used := sharedUsed.Load() - before; used != 0 {
		t.Errorf("%d bytes are counted after sends that were refused", used)
	}
}

// A wait ends with its context and with the channel's close, and a waiting
// receiver gets a value straight from a sender on a channel with no room.
func TestSharedChannelWaits(t *testing.T) {
	c := newSharedChan(0)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
	defer cancel()
	if _, state := c.recv(ctx); state != chanEnded {
		t.Errorf("a receive whose context ended: state %d", state)
	}
	if state, _ := c.send(ctx, []byte("v")); state != chanEnded {
		t.Errorf("a send whose context ended: state %d", state)
	}
	got := make(chan string, 1)
	go func() {
		value, _ := c.recv(context.Background())
		got <- string(value)
	}()
	if state, _ := c.send(context.Background(), []byte("handed over")); state != chanWent {
		t.Errorf("a send to a waiting receiver: state %d", state)
	}
	if v := <-got; v != "handed over" {
		t.Errorf("received %q", v)
	}
	waiting := make(chan int, 2)
	go func() { _, state := c.recv(context.Background()); waiting <- state }()
	go func() { state, _ := c.send(context.Background(), []byte("never taken")); waiting <- state }()
	time.Sleep(5 * time.Millisecond) // either order of the two is right: they may meet, or both see the close
	c.close()
	for i := 0; i < 2; i++ {
		if state := <-waiting; state != chanShut && state != chanWent {
			t.Errorf("a wait that the close ended: state %d", state)
		}
	}
}
