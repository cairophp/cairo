package sapi

import (
	"context"
	"testing"
)

// A call whose fiber has left takes no turn: it would wait behind the calls
// that hold the threads, with its memory, for as long as they take.
func TestLibcTurnEndsWithItsContext(t *testing.T) {
	for range cap(libcSlots) {
		libcSlots <- struct{}{}
	}
	t.Cleanup(func() {
		for range cap(libcSlots) {
			<-libcSlots
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	got := make(chan bool)
	go func() { got <- libcTurn(ctx) }()
	cancel()
	if <-got {
		t.Fatal("a call took a turn with every thread taken")
	}
	<-libcSlots
	if !libcTurn(context.Background()) {
		t.Fatal("a call took no turn with a thread free")
	}
}
