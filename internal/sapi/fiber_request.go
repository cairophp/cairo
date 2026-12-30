package sapi

/*
#include "fiber_request.h"
*/
import "C"

// Each request's own superglobals, headers and page in fiber mode
// (fiber_request.c): cairo_request_begin(), called by Superglobals::begin(),
// and cairo_request_used(), called by HttpAnswer.
func init() {
	registerC(&C.cairo_fiber_request)
}
