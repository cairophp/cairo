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

func TestPHPName(t *testing.T) {
	for name, want := range map[string]string{
		"ping":                "Native\\ping",
		"geo.distance":        "Native\\Geo\\distance",
		"user_profile.get":    "Native\\UserProfile\\get",
		"orders.v2.mark_paid": "Native\\Orders\\V2\\mark_paid",
		"a_.b__c9.d_":         "Native\\A\\BC9\\d_",
	} {
		if got := PHPName(name); got != want {
			t.Errorf("%s: got %s, want %s", name, got, want)
		}
	}
}

func TestRegister(t *testing.T) {
	call := func(context.Context, []byte, []byte) ([]byte, *Failure) { return nil, nil }
	Register(Func{Name: "b.two", Call: call})
	Register(Func{Name: "a.one", Quick: true, Call: call})
	Register(Func{Name: "user_profile.get", Call: call})
	for want, f := range map[string]Func{
		"twice": {Name: "a.one", Call: call},
		"functions user_profile.get and userprofile.get are the same PHP function, Native\\Userprofile\\get()": {Name: "userprofile.get", Call: call},
		"not a function": {Name: "A.one", Call: call},
		"has no code":    {Name: "c.three"},
		"a parameter that PHP cannot name: per-page":    {Name: "d.four", Call: call, Params: []Param{{Name: "per-page"}}},
		"a parameter that PHP cannot name: this":        {Name: "d.four", Call: call, Params: []Param{{Name: "this"}}},
		"two parameters named a":                        {Name: "d.four", Call: call, Params: []Param{{Name: "a"}, {Name: "a"}}},
		"the parameter b after one that may be left ou": {Name: "d.four", Call: call, Params: []Param{{Name: "a", Optional: true}, {Name: "b"}}},
		"more parameters than":                          {Name: "d.four", Call: call, Params: make([]Param, MaxParams+1)},
		"a parameter of no kind":                        {Name: "d.four", Call: call, Params: []Param{{Name: "a", Kind: Array + 1}}},
		"a result of no kind":                           {Name: "d.four", Call: call, Result: 77},
		"waits and is called with numbers alone":        {Name: "d.four", Call: call, Scalars: func([]uint64) (uint64, *Failure) { return 0, nil }},
		"is not a functi":                               {Name: "", Call: call},
	} {
		if msg := panics(func() { Register(f) }); !strings.Contains(msg, want) {
			t.Errorf("%q: got %q", want, msg)
		}
	}
	OnStart(func(context.Context) error { return nil })
	got := All()
	if len(got) != 3 || got[0].Name != "a.one" || !got[0].Quick || got[1].Name != "b.two" || got[2].Name != "user_profile.get" {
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
