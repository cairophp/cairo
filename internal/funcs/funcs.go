// Package funcs is the registry of native functions: the functions that an
// app compiled into the binary for its PHP code to call. A language's side
// writes it (for Go, the public package at the root of this module) and
// the adapter in internal/sapi reads it. It holds no type of an app: a
// function is a name, a kind and a call on bytes.
package funcs

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
)

// Call runs a function. args is what PHP passed, in internal/wire's form;
// the answer is the result in the same form, appended to out (which may be
// nil), or what failed. args is the caller's, and only for the length of
// the call: a quick function reads what its PHP thread packed where that
// is, and the thread packs its next call into the same memory. So a Call
// keeps no slice of args, and no string that shares its bytes.
type Call func(ctx context.Context, args, out []byte) ([]byte, *Failure)

// Failure is why a call has no result. PHP code tells failures apart by
// their kind.
type Failure struct {
	Kind    string
	Message string
}

// The kinds that Cairo itself gives a failure.
const (
	Unknown   = "unknown"   // no function has the name
	Arguments = "arguments" // the arguments do not fit the function's
	Failed    = "error"     // the function returned an error that names no kind
	Internal  = "internal"  // the function panicked, or its result cannot cross
)

// Func is one registered function.
type Func struct {
	Name string
	// Quick is for a function that never waits: it runs on the PHP thread
	// that calls it. Any other runs on a goroutine while the calling fiber
	// is suspended.
	Quick bool
	// In and Out name the types of the arguments and the result, for
	// `cairo funcs`.
	In, Out string
	Call    Call

	// Params are the parameters of the function's own PHP function
	// (direct.go). With none it takes one array, the one Call reads.
	Params []Param
	// Result is what the PHP function returns, and ResultDoc that for
	// PHP's tools.
	Result     Kind
	ResultNull bool
	ResultDoc  string
	// Scalars is the call with numbers alone, for a quick function whose
	// parameters and result are all Bool, Int or Float.
	Scalars Scalars
}

var (
	all      = map[string]Func{}
	phpNames = map[string]string{} // a PHP function's name in lowercase to the function that has it
	sealed   atomic.Bool
)

// MaxName is the most bytes a function's name has.
const MaxName = 64

// ValidName is whether name can be a function's: lowercase words of letters,
// digits and underscores, each beginning with a letter, joined by dots.
func ValidName(name string) bool {
	if len(name) == 0 || len(name) > MaxName {
		return false
	}
	start := true
	for i := 0; i < len(name); i++ {
		switch c := name[i]; {
		case c >= 'a' && c <= 'z':
			start = false
		case !start && (c >= '0' && c <= '9' || c == '_'):
		case !start && c == '.':
			start = true
		default:
			return false
		}
	}
	return !start
}

// Register adds a function. It is for init(): the table is not locked, and
// the engine takes it before the first PHP thread starts. A name that is
// malformed or taken is a mistake in the program, and panics, as
// http.Handle does.
func Register(f Func) {
	switch {
	case sealed.Load():
		panic("cairo: function " + f.Name + " registered after the start: register from init()")
	case !ValidName(f.Name):
		panic(fmt.Sprintf("cairo: %q is not a function name: lowercase words joined by dots, %d bytes at most", f.Name, MaxName))
	case f.Call == nil:
		panic("cairo: function " + f.Name + " has no code")
	}
	if _, taken := all[f.Name]; taken {
		panic("cairo: function " + f.Name + " registered twice")
	}
	if wrong := described(f); wrong != "" {
		panic("cairo: function " + f.Name + " " + wrong)
	}
	// PHP knows a function without regard to case.
	php := strings.ToLower(PHPName(f.Name))
	if other, taken := phpNames[php]; taken {
		panic("cairo: functions " + other + " and " + f.Name + " are the same PHP function, " + PHPName(f.Name) + "()")
	}
	phpNames[php] = f.Name
	all[f.Name] = f
}

// All returns the registered functions by name, and ends registration.
func All() []Func {
	sealed.Store(true)
	out := make([]Func, 0, len(all))
	for _, f := range all {
		out = append(out, f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
