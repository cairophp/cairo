package sapi

/*
#include "fiber_request.h"
#include "header_callback.h"
*/
import "C"

// Each request's own superglobals, headers and page in fiber mode
// (fiber_request.c): cairo_request_begin(), called by Superglobals::begin(),
// and cairo_request_used(), called by HttpAnswer. With them what
// header_register_callback() set, which HttpOutput calls.
func init() {
	registerC(&C.cairo_fiber_request)
	registerC(&C.cairo_header_callbacks)
}
