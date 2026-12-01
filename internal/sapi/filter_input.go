package sapi

/*
#include "filter_input.h"
*/
import "C"

// filter_input() finds the input of a request whose superglobals Cairo's
// PHP built (filter_input.c): Superglobals::fill() names the arrays, and
// request_state.c ends them with an isolated request.
func init() {
	registerC(&C.cairo_filter_input)
}
