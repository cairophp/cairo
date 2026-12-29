package test

import (
	"slices"
	"strings"
)

// commandLine is how args, a path with flags on either side of it, are given
// to the binary: a program of examples/ with `cairo run`, whose flags stand
// before the file, and anything else, a front controller (index.php) of
// examples/ too, with `cairo serve`.
func commandLine(args ...string) []string {
	i := slices.IndexFunc(args, func(a string) bool {
		return strings.HasPrefix(a, "../examples/") && strings.HasSuffix(a, ".php") && !strings.HasSuffix(a, "/index.php")
	})
	if i < 0 {
		return append([]string{"serve"}, args...)
	}
	return slices.Concat([]string{"run"}, args[:i], args[i+1:], args[i:i+1])
}
