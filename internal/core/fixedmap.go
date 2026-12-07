package core

// #include "fixedmap.h"
import "C"

// fixedMapProbe says what becomes of a mapped page when its address is
// asked for as opcache asks for its shared memory (cairo_fixedmap_probe).
// It is here for the test: a test file cannot use cgo.
func fixedMapProbe() int {
	return int(C.cairo_fixedmap_probe())
}
