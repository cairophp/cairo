package test

import (
	"reflect"
	"sync"
	"testing"
	"time"
)

// select() is C from its cases to its wait (internal/core/select.c). The
// channels' side of it is in channel_core_test.go.

// Of two cases that can go, each goes about as often, and the order is
// drawn from no sequence that the script seeded.
func TestSelectTakesAnyCaseThatCanGo(t *testing.T) {
	got := getJSON(t, "/select/fair")
	want := map[string]any{"both": true, "all": 400.0, "own_sequence": true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("/select/fair = %v, want %v", got, want)
	}
}

// What is neither a Channel nor [Channel, value] is refused by its key,
// before any case is tried.
func TestSelectRefusesWhatIsNoCase(t *testing.T) {
	got := getJSON(t, "/select/refused")
	want := map[string]any{
		"no cases":    "select() with no cases and no timeout would wait forever",
		"a string":    "select() case 'job' must be a Channel or [Channel, value]",
		"a number":    "select() case '7' must be a Channel or [Channel, value]",
		"three":       "select() case 'out' must be a Channel or [Channel, value]",
		"named":       "select() case 'out' must be a Channel or [Channel, value]",
		"value first": "select() case 'out' must be a Channel or [Channel, value]",
		"untouched":   0.0,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("/select/refused = %v, want %v", got, want)
	}
}

// A select() that waits suspends its fiber alone: 50 requests that each
// wait a second in two of them take about a second on one PHP thread.
func TestSelectWaitSuspendsOnlyItsFiber(t *testing.T) {
	const n = 50
	start := time.Now()
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got := getJSON(t, "/select/wait?s=1")
			want := map[string]any{"nothing": []any{nil, nil, false}, "timeout": []any{nil, nil, false}, "waited": true}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("/select/wait = %v, want %v", got, want)
			}
		}()
	}
	wg.Wait()
	if took := time.Since(start); took > 3*time.Second {
		t.Fatalf("%d requests that wait 1 s in select() took %s on 1 PHP thread", n, took)
	}
}

// A context's done() channel closes at the context's deadline, which no
// fiber tells of: a select() that waits on one looks again then.
func TestSelectSeesADeadlineCloseItsDoneChannel(t *testing.T) {
	got := getJSON(t, "/select/done")
	want := map[string]any{
		"first":   []any{"soon", nil, false},
		"second":  []any{"later", nil, false},
		"in_time": true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("/select/done = %v, want %v", got, want)
	}
}

// A case that is a reference can be given another value while its select()
// waits: the select() holds the channels and the value it began with, so
// the channel that lost its last variable is still there to leave.
func TestSelectHoldsItsCasesWhileItWaits(t *testing.T) {
	got := getJSON(t, "/select/held")
	want := map[string]any{
		"first":    []any{"out", nil, true},
		"received": "began with",
		"second":   []any{nil, nil, false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("/select/held = %v, want %v", got, want)
	}
}
