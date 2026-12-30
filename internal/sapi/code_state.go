package sapi

/*
#include "code_state.h"
*/
import "C"

// The code of each request that runs a script in fiber mode (code_state.c):
// cairo_code_begin() and cairo_code_finish(), called by Scripts::run().
func init() {
	registerC(&C.cairo_code_state)
}
