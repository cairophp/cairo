package core

import "testing"

// While PHP starts, a mapping asked for as opcache asks for its shared
// memory replaces nothing: an address that is taken is refused, and a free
// one is given. At any other time the call is the system call.
func TestStartupMappingReplacesNothing(t *testing.T) {
	seen := fixedMapProbe()
	switch {
	case seen == -2:
		t.Skip("under the address sanitizer the binary does not define mmap()")
	case seen < 0:
		t.Fatal("the probe could not map a page")
	}
	for bit, what := range []string{
		"a taken address was not refused, or the page there changed",
		"a free address was not given as asked",
		"outside PHP's startup the call was not the system call's: the page was not replaced",
	} {
		if seen&(1<<bit) == 0 {
			t.Error(what)
		}
	}
}
