package core

// #include "fixedmap.h"
import "C"

// fixedMapProbe says what becomes of a mapped page when its address is
// asked for as opcache asks for its shared memory (cairo_fixedmap_probe).
// It is here for the test: a test file cannot use cgo.
func fixedMapProbe() int {
	return int(C.cairo_fixedmap_probe())
}

// sharedMapProbe says where shared anonymous memory of that many bytes
// lands when it is asked for with no address, while PHP starts or not
// (cairo_fixedmap_probe_shared).
func sharedMapProbe(bytes int, starting bool) int {
	guard := C.int(0)
	if starting {
		guard = 1
	}
	return int(C.cairo_fixedmap_probe_shared(C.size_t(bytes), guard))
}
