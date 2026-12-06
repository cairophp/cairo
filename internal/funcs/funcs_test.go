package funcs

import (
	"context"
	"strings"
	"testing"
)

func TestValidName(t *testing.T) {
	good := []string{"a", "geo.distance", "orders.v2.mark_paid", "x9", strings.Repeat("a", MaxName)}
	bad := []string{"", ".", "geo.", ".geo", "geo..distance", "Geo.distance", "geo-distance", "9lives", "geo.9",
		"_x", "a._b", "fn:geo", "geo distance", "geo\n", "géo", strings.Repeat("a", MaxName+1)}
	for _, name := range good {
		if !ValidName(name) {
			t.Errorf("%q refused", name)
		}
	}
	for _, name := range bad {
		if ValidName(name) {
			t.Errorf("%q taken", name)
		}
	}
}

func panics(f func()) (msg string) {
	defer func() {
		if r := recover(); r != nil {
			msg, _ = r.(string)
		}
	}()
	f()
	return ""
}

func TestRegister(t *testing.T) {
	call := func(context.Context, []byte, []byte) ([]byte, *Failure) { return nil, nil }
	Register(Func{Name: "b.two", Call: call})
	Register(Func{Name: "a.one", Quick: true, Call: call})
	for want, f := range map[string]Func{
		"twice":           {Name: "a.one", Call: call},
		"not a function":  {Name: "A.one", Call: call},
		"has no code":     {Name: "c.three"},
		"is not a functi": {Name: "", Call: call},
	} {
		if msg := panics(func() { Register(f) }); !strings.Contains(msg, want) {
			t.Errorf("%q: got %q", want, msg)
		}
	}
	OnStart(func(context.Context) error { return nil })
	got := All()
	if len(got) != 2 || got[0].Name != "a.one" || !got[0].Quick || got[1].Name != "b.two" {
		t.Fatalf("got %+v", got)
	}
	if msg := panics(func() { Register(Func{Name: "late.one", Call: call}) }); !strings.Contains(msg, "after the start") {
		t.Errorf("a function registered after All(): %q", msg)
	}
	if msg := panics(func() { OnStart(nil) }); !strings.Contains(msg, "after the start") || len(Starts()) != 1 {
		t.Errorf("OnStart after All(): %q, %d kept", msg, len(Starts()))
	}
}

func TestCallHandlerNeedsAServer(t *testing.T) {
	if _, failed := CallHandler(context.Background(), "a.one", nil); failed == nil || failed.Kind != NotRunning {
		t.Fatalf("with no server: %+v", failed)
	}
	ServeHandlers(func(_ context.Context, name string, args []byte) ([]byte, *Failure) {
		return append([]byte(name), args...), nil
	})
	t.Cleanup(func() { ServeHandlers(nil) })
	if res, failed := CallHandler(context.Background(), "a.one", []byte("!")); failed != nil || string(res) != "a.one!" {
		t.Fatalf("got %q, %+v", res, failed)
	}
}
