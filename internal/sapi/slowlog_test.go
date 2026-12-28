package sapi

import (
	"testing"
	"time"
)

func TestOpKind(t *testing.T) {
	for op, want := range map[string]waitKind{
		"waitset": waitHTTP, "wait": waitSocket,
		"dial": waitConnect, "lookup": waitConnect, "starttls": waitConnect,
		"sleep": waitSleep, "park": waitChannel, "offload": waitOffload,
		"grpc.call": waitGRPC, "cache.purge": waitOther,
		"net.dial": waitConnect, "net.lookup": waitConnect, "net.read": waitSocket,
		"sync.chan.recv": waitChannel, "sync.lock.acquire": waitChannel,
	} {
		if got := opKind(op); got != want {
			t.Errorf("opKind(%q) = %s, want %s", op, waitKindNames[got], waitKindNames[want])
		}
	}
}

// Two waits that overlap count once towards the time spent waiting.
func TestReqTimingOverlap(t *testing.T) {
	r := &reqTiming{start: time.Now().Add(-100 * time.Millisecond)}
	r.since = r.start
	a := r.WaitBegin()
	b := r.WaitBegin()
	r.WaitEnd("sleep", a)
	r.WaitEnd("sleep", b)
	if n := r.count[waitSleep].Load(); n != 2 {
		t.Fatalf("count = %d", n)
	}
	if php := r.phpTime(time.Now()); php < 95*time.Millisecond || php > 200*time.Millisecond {
		t.Errorf("phpTime = %s, want about 100ms (the waits took no time)", php)
	}
}
