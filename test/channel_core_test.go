package test

import (
	"reflect"
	"testing"
)

// A channel keeps its values and whoever waits on it in C, a fiber parked
// in recv() or send() and a case of a select() side by side. These are the
// places where the two meet.

// Eight workers in select() and one fiber in recv() share a channel: each
// job is done once, by one of them.
func TestChannelSharedByWorkers(t *testing.T) {
	got := getJSON(t, "/chan/edges/pool")
	want := map[string]any{"each_once": true, "by_all": 500.0, "nobody_waits": true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("/chan/edges/pool = %v, want %v", got, want)
	}
}

// A select() that went with one case leaves nothing on the channels of the
// others, and one that names a channel twice takes one value from it.
func TestSelectLeavesNoCaseBehind(t *testing.T) {
	got := getJSON(t, "/chan/edges/select")
	want := map[string]any{
		"took":              []any{"b", "to b", true},
		"a_has_no_receiver": true,
		"twice":             []any{[]any{"first", "once", true}, false},
		"both_ways":         []any{"mine", []any{"send", nil, true}, false, false},
		"timeout":           []any{[]any{nil, nil, false}, false, false},
		"sent":              []any{map[string]any{"k": "v"}, []any{"out", nil, true}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("/chan/edges/select = %v, want %v", got, want)
	}
}

// close() tells every fiber that waits, however it waits: a receiver that
// no value comes, a sender with Channel\Closed. What was buffered is still
// received.
func TestChannelCloseTellsWhoeverWaits(t *testing.T) {
	got := getJSON(t, "/chan/edges/close")
	want := map[string]any{
		"receivers": []any{"Closed: channel closed", `["in",null,false]`, "[]"},
		"senders":   []any{"Closed: channel closed", "Closed: channel closed"},
		"drained":   []any{"buffered", false, true, 0.0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("/chan/edges/close = %v, want %v", got, want)
	}
}

// A fiber parked on a channel leaves when its context ends and leaves no
// wait behind; a value that is there is taken under an ended context too;
// a context's done() channel is closed by its context alone.
func TestChannelWaitUnderAnEndedContext(t *testing.T) {
	got := getJSON(t, "/chan/edges/ended")
	want := map[string]any{
		"waiting":      []any{"canceled", "canceled"},
		"left_nothing": []any{false, false},
		"ended_before": []any{"ready", "canceled", nil, "canceled"},
		"done_channel": []any{
			true, []any{"done", nil, false}, 0.0,
			"send: cannot send on a context's done() channel",
			"close: a context's done() channel closes when the context ends",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("/chan/edges/ended = %v, want %v", got, want)
	}
}

// A channel is no value to copy: it cannot be cloned or serialized. What it
// holds is seen by PHP's collector, its buffer grows with its values and
// not with its capacity, and a value is sent as an argument is passed.
func TestChannelAsAnObject(t *testing.T) {
	got := getJSON(t, "/chan/edges/object")
	want := map[string]any{
		"refused": map[string]any{
			"clone":     "Error",
			"serialize": "Exception",
			"negative":  "InvalidArgumentException",
		},
		"cycle_collected": true,
		"wide":            []any{true, 1000.0, true, true},
		"values":          []any{[]any{"a"}, true, 2.0, 0.0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("/chan/edges/object = %v, want %v", got, want)
	}
}

// A channel passes over the case of a select() that went with another case
// and has not run since, and the value of that case goes only once the
// select() is off every channel: its destructor may send on that very
// channel.
func TestChannelIsInOrderBeforeADestructorRuns(t *testing.T) {
	got := getJSON(t, "/chan/edges/destructor")
	want := map[string]any{
		"took": "first", "then_holds": 1.0, "selected": []any{"other", "goes", true},
		"next": "second", "left": []any{0.0, false},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("/chan/edges/destructor = %v, want %v", got, want)
	}
}

// A channel that is freed is gone before it lets go of what it held: the
// destructor of a value that looks for its channel through a weak reference
// finds none, where it once got a channel whose memory was freed next.
func TestChannelIsGoneBeforeItsValuesAre(t *testing.T) {
	got := getJSON(t, "/chan/edges/freed")
	want := map[string]any{"found": []any{false}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("/chan/edges/freed = %v, want %v", got, want)
	}
}
