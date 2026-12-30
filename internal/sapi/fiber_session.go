package sapi

/*
#include "fiber_session.h"
*/
import "C"

func init() {
	registerC(&C.cairo_fiber_session)
}
