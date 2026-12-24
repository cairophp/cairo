package middleware

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"
)

type parentKey struct{}

// both makes a deadline and the standard library's context for the same
// time, under parents of their own that hold the same value.
func both(t *testing.T, in time.Duration) (ours *deadline, std context.Context, cancelParents func()) {
	t.Helper()
	base := context.WithValue(context.Background(), parentKey{}, "parent")
	p1, c1 := context.WithCancel(base)
	p2, c2 := context.WithCancel(base)
	at := time.Now().Add(in)
	ours = &deadline{Context: p1, at: at}
	std, stop := context.WithDeadline(p2, at)
	t.Cleanup(func() { ours.end(); stop(); c1(); c2() })
	return ours, std, func() { c1(); c2() }
}

// ended waits for ctx to end, which it must within ten seconds.
func ended(t *testing.T, ctx context.Context) {
	t.Helper()
	select {
	case <-ctx.Done():
	case <-time.After(10 * time.Second):
		t.Fatal("the context never ended")
	}
}

func open(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	default:
		return true
	}
}

// same fails when ours does not say what the standard library's context
// says: its error, its cause, whether it has ended, its deadline, a value.
func same(t *testing.T, ours, std context.Context) {
	t.Helper()
	if got, want := ours.Err(), std.Err(); got != want {
		t.Errorf("Err: got %v, the standard context says %v", got, want)
	}
	if got, want := context.Cause(ours), context.Cause(std); got != want {
		t.Errorf("Cause: got %v, the standard context says %v", got, want)
	}
	if got, want := open(ours), open(std); got != want {
		t.Errorf("open: got %v, the standard context says %v", got, want)
	}
	a, _ := ours.Deadline()
	b, ok := std.Deadline()
	if !ok || !a.Equal(b) {
		t.Errorf("Deadline: got %v, the standard context says %v", a, b)
	}
	if got := ours.Value(parentKey{}); got != "parent" {
		t.Errorf("the parent's value: %v", got)
	}
}

func pending(ctx context.Context) bool {
	_, _, ok := Pending(ctx)
	return ok
}

// A deadline says what context.WithDeadline's context says, whatever ends
// it and whether something asked it before or not.
func TestDeadlineIsTheStandardContext(t *testing.T) {
	t.Run("in time and never asked", func(t *testing.T) {
		ours, std, _ := both(t, time.Hour)
		parent, at, ok := Pending(ours)
		if !ok || parent != ours.Context || !at.Equal(ours.at) {
			t.Fatalf("Pending: %v, %v, %v", parent, at, ok)
		}
		if ours.Err() != nil || std.Err() != nil {
			t.Fatalf("ended early: %v, %v", ours.Err(), std.Err())
		}
		if ours.real.Load() != nil {
			t.Fatal("the standard context was made for a question that needs none")
		}
		a, _ := ours.Deadline()
		b, _ := std.Deadline()
		if !a.Equal(b) {
			t.Fatalf("deadline %v, want %v", a, b)
		}
	})
	t.Run("the deadline passes, asked", func(t *testing.T) {
		ours, std, _ := both(t, 20*time.Millisecond)
		done := ours.Done()
		if pending(ours) {
			t.Fatal("still pending after Done()")
		}
		if done != ours.Done() {
			t.Fatal("Done() returned another channel")
		}
		ended(t, ours)
		ended(t, std)
		same(t, ours, std)
	})
	t.Run("the deadline passes, never asked", func(t *testing.T) {
		ours, std, _ := both(t, 20*time.Millisecond)
		ended(t, std)
		if got := ours.Err(); got != context.DeadlineExceeded {
			t.Fatalf("Err past the deadline: %v", got)
		}
		same(t, ours, std)
		if pending(ours) {
			t.Fatal("pending past its deadline")
		}
	})
	t.Run("the parent ends, never asked", func(t *testing.T) {
		ours, std, cancel := both(t, time.Hour)
		cancel()
		if got := ours.Err(); got != context.Canceled {
			t.Fatalf("Err: %v", got)
		}
		ended(t, ours)
		same(t, ours, std)
	})
	t.Run("the parent ends, asked", func(t *testing.T) {
		ours, std, cancel := both(t, time.Hour)
		done := ours.Done()
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("the parent's end did not end it")
		}
		same(t, ours, std)
	})
	t.Run("the handler returns, never asked", func(t *testing.T) {
		ours, _, _ := both(t, time.Hour)
		ours.end()
		if pending(ours) {
			t.Fatal("pending after its handler returned")
		}
		if got := ours.Err(); got != context.Canceled {
			t.Fatalf("Err: %v", got)
		}
		if open(ours) {
			t.Fatal("open after its handler returned")
		}
		if got := context.Cause(ours); got != context.Canceled {
			t.Fatalf("Cause: %v", got)
		}
	})
	t.Run("the handler returns, asked", func(t *testing.T) {
		ours, _, _ := both(t, time.Hour)
		done := ours.Done()
		ours.end()
		select {
		case <-done:
		default:
			t.Fatal("open after its handler returned")
		}
		if got := ours.Err(); got != context.Canceled {
			t.Fatalf("Err: %v", got)
		}
	})
}

// What the standard library derives from a deadline ends with it, and asks
// it as it is made, so nothing is pending behind a context that can end by
// itself. A value around it leaves it pending.
func TestDerivedFromADeadline(t *testing.T) {
	type key struct{}
	t.Run("a value", func(t *testing.T) {
		ours, _, _ := both(t, time.Hour)
		ctx := context.WithValue(ours, key{}, 7)
		parent, _, ok := Pending(ctx)
		if !ok || parent != ours.Context {
			t.Fatal("a value hid the pending deadline")
		}
		if ctx.Value(key{}) != 7 || ctx.Value(parentKey{}) != "parent" {
			t.Fatal("a value was lost")
		}
	})
	t.Run("a child ends at the deadline", func(t *testing.T) {
		ours, _, _ := both(t, 20*time.Millisecond)
		child, cancel := context.WithCancel(ours)
		defer cancel()
		if pending(ours) || pending(child) {
			t.Fatal("pending behind a context that can end by itself")
		}
		ended(t, child)
		if child.Err() != context.DeadlineExceeded || context.Cause(child) != context.DeadlineExceeded {
			t.Fatalf("the child ended with %v, cause %v", child.Err(), context.Cause(child))
		}
	})
	t.Run("a child's end is its own", func(t *testing.T) {
		ours, _, _ := both(t, time.Hour)
		child, cancel := context.WithCancel(ours)
		cancel()
		ended(t, child)
		if ours.Err() != nil {
			t.Fatalf("a child ended its parent: %v", ours.Err())
		}
	})
	t.Run("a child ends with the handler", func(t *testing.T) {
		ours, _, _ := both(t, time.Hour)
		child, cancel := context.WithTimeout(ours, time.Hour)
		defer cancel()
		ours.end()
		ended(t, child)
		if child.Err() != context.Canceled {
			t.Fatalf("the child ended with %v", child.Err())
		}
	})
	t.Run("AfterFunc", func(t *testing.T) {
		ours, _, _ := both(t, 20*time.Millisecond)
		ran := make(chan struct{})
		context.AfterFunc(ours, func() { close(ran) })
		select {
		case <-ran:
		case <-time.After(10 * time.Second):
			t.Fatal("the function never ran")
		}
	})
	t.Run("without cancel", func(t *testing.T) {
		ours, _, _ := both(t, time.Hour)
		ctx := context.WithoutCancel(ours)
		ours.end()
		if ctx.Err() != nil || ctx.Done() != nil {
			t.Fatal("a context without cancel ended")
		}
	})
}

// The standard context is made once, whoever asks first and while the
// handler returns (run with -race).
func TestDeadlineAskedFromManyGoroutines(t *testing.T) {
	for range 200 {
		ours := &deadline{Context: context.Background(), at: time.Now().Add(time.Hour)}
		var wg sync.WaitGroup
		dones := make([]<-chan struct{}, 8)
		for i := range dones {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_ = ours.Err()
				_ = ours.Value(parentKey{})
				_, _, _ = Pending(ours)
				dones[i] = ours.Done()
			}()
		}
		ours.end()
		wg.Wait()
		for _, done := range dones {
			if done != dones[0] {
				t.Fatal("two contexts were made for one deadline")
			}
		}
		select {
		case <-dones[0]:
		default:
			t.Fatal("open after its handler returned")
		}
	}
}

// The middleware gives a request its deadline with no timer, ends the
// context when the handler returns, and leaves a request alone that has a
// deadline already or that the server says lasts as long as its client.
func TestTimeoutMiddleware(t *testing.T) {
	var seen context.Context
	inner := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = r.Context() })
	serve := func(h http.Handler, ctx context.Context) {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil).WithContext(ctx))
	}
	t.Run("a deadline, pending", func(t *testing.T) {
		before := time.Now()
		var wasPending bool
		h := timeoutHTTP(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			seen, wasPending = r.Context(), pending(r.Context())
		}), 30*time.Second, nil)
		serve(h, context.Background())
		at, ok := seen.Deadline()
		if !ok || at.Before(before.Add(30*time.Second)) || at.After(time.Now().Add(30*time.Second)) {
			t.Fatalf("deadline %v, %v", at, ok)
		}
		if !wasPending {
			t.Fatal("not pending in its handler")
		}
		if seen.Err() != context.Canceled || pending(seen) {
			t.Fatalf("after the handler: %v, pending %v", seen.Err(), pending(seen))
		}
	})
	t.Run("a deadline before it", func(t *testing.T) {
		parent, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		serve(timeoutHTTP(inner, 30*time.Second, nil), parent)
		at, _ := seen.Deadline()
		if want, _ := parent.Deadline(); !at.Equal(want) {
			t.Fatalf("deadline %v, want the earlier one %v", at, want)
		}
		if pending(seen) {
			t.Fatal("pending with two deadlines")
		}
	})
	t.Run("a route that is not timed", func(t *testing.T) {
		serve(timeoutHTTP(inner, 30*time.Second, func(*http.Request) bool { return true }), context.Background())
		if _, ok := seen.Deadline(); ok {
			t.Fatal("a deadline on a route that has none")
		}
	})
}

// What the timeout costs a request whose handler reads the deadline and
// answers, as the engine does for a request that PHP answers in time.
func BenchmarkTimeout(b *testing.B) {
	var at time.Time
	read := http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { at, _ = r.Context().Deadline() })
	// A server's request has a context that its connection's end cancels.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequest("GET", "/", nil).WithContext(ctx)
	for name, h := range map[string]http.Handler{
		"none":    read,
		"timeout": timeoutHTTP(read, 30*time.Second, nil),
	} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				h.ServeHTTP(nil, req)
			}
		})
	}
	_ = at
}
