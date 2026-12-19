package phpext

import (
	"math"
	"regexp"
	"sync"
)

// pattern is a regular expression that is compiled when it is first used,
// with the lengths of what it takes. The runtime links this package, whose
// config checks cairo.yml's build: with it: compiled as the program
// started, these patterns were 1.5 ms of every start, with or without a
// build: to check. A length is bounded here rather than by a counted
// repetition ({0,255}), which Go compiles into as many states.
type pattern struct {
	re       func() *regexp.Regexp
	min, max int
}

func lazy(expr string) pattern {
	return bound(0, math.MaxInt, expr)
}

func bound(min, max int, expr string) pattern {
	return pattern{sync.OnceValue(func() *regexp.Regexp { return regexp.MustCompile(expr) }), min, max}
}

// MatchString says whether s has a length in bounds and matches.
func (p pattern) MatchString(s string) bool {
	return len(s) >= p.min && len(s) <= p.max && p.re().MatchString(s)
}
