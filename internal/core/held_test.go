package core

import (
	"sync"
	"testing"
)

// The request that a thread was given last is stored with its call in the
// thread's table, under the same lock: held(), which a thread that ended
// asks from another goroutine, never names a request whose call is not in
// the table yet, and so never ends the slot of one that is still to be
// served.
func TestHeldSeesTheLastRequestWithItsCall(t *testing.T) {
	th := &thread{box: &mailbox{}, calls: map[int64]*call{}, gone: true} // gone: pushCall queues nothing
	var wg sync.WaitGroup
	stop := make(chan struct{})
	var named []int64
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			if id := th.held(); id != 0 {
				named = append(named, id)
			}
		}
	}()
	for id := int64(1); id <= 20000; id++ {
		th.sendMu.RLock() // begin's caller holds it
		if err := th.begin(&call{id: id}, nil, nil); err != nil {
			t.Fatal(err)
		}
		if got := th.last.Load(); got != id {
			t.Fatalf("after the call of request %d, the last request is %d", id, got)
		}
	}
	close(stop)
	wg.Wait()
	if len(named) > 0 {
		t.Errorf("held() named %d requests whose calls were still in the table, the first %d", len(named), named[0])
	}
}
