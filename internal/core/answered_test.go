package core

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/cairophp/cairo/internal/wire"
)

// endProbe keeps what a request's probe was told of its end.
type endProbe struct{ ends []string }

func (p *endProbe) WaitBegin() time.Time          { return time.Time{} }
func (p *endProbe) WaitEnd(string, time.Time)     {}
func (p *endProbe) Ran(time.Duration)             {}
func (p *endProbe) Done(_ wire.Event, end string) { p.ends = append(p.ends, end) }

// A thread's loop answers a call with nothing when the call's context ended
// before its PHP began. That is no answer of PHP's, which a server would try
// to read: the caller gets the context's error, also with a deadline that
// nothing has watched yet.
func TestAnEmptyAnswerOfAnEndedCallIsItsContextsError(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	passed, _ := late(t, -time.Second)
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		answer *reply
		err    error
		ends   []string
	}{
		{"past its deadline", passed, &reply{}, context.DeadlineExceeded, []string{"deadline_exceeded"}},
		{"its client left", canceled, &reply{}, context.Canceled, []string{"canceled"}},
		{"nothing in an answer of PHP's", context.Background(), &reply{}, nil, []string{""}},
		{"PHP's answer after the end", canceled, &reply{meta: []byte("meta")}, nil, []string{""}},
		{"the thread died", context.Background(), nil, ErrThreadStopped, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := &endProbe{}
			r := requests.Get().(*request)
			r.call.release, r.call.probe = func() {}, p
			_, err := answered(tc.ctx, r, nil, tc.answer)
			if !errors.Is(err, tc.err) {
				t.Errorf("the error is %v, want %v", err, tc.err)
			}
			if len(p.ends) != len(tc.ends) || (len(p.ends) == 1 && p.ends[0] != tc.ends[0]) {
				t.Errorf("the probe was told %q, want %q", p.ends, tc.ends)
			}
		})
	}
}
