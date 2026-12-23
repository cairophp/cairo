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

// While PHP starts, shared anonymous memory that is asked for with no
// address begins at a multiple of 2 MiB, where the kernel can map it with
// huge pages, and the room that was reserved around it is given back.
// Memory of less than one huge page is left where the kernel puts it.
func TestStartupSharedMemoryBeginsAtAHugePage(t *testing.T) {
	const mib = 1 << 20
	for _, bytes := range []int{2 * mib, 8 * mib, 8*mib + 4096, 8*mib + 100} {
		// More than once: the kernel's own choice is a multiple now and
		// then, and another thread can map the page behind right away.
		givenBack := false
		for try := 0; try < 8; try++ {
			seen := sharedMapProbe(bytes, true)
			switch {
			case seen == -2:
				t.Skip("under the address sanitizer the binary does not define mmap()")
			case seen < 0:
				t.Fatalf("%d bytes: the mapping failed", bytes)
			case seen&1 == 0:
				t.Fatalf("%d bytes: the memory does not begin at a multiple of 2 MiB", bytes)
			}
			givenBack = givenBack || seen&2 != 0
		}
		if !givenBack {
			t.Errorf("%d bytes: the page behind the memory stayed mapped", bytes)
		}
	}
	if seen := sharedMapProbe(mib, true); seen < 0 {
		t.Fatal("1 MiB: the mapping failed")
	}
}
