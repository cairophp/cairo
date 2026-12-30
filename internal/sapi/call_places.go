package sapi

/*
#include "extension.h"
extern const cairo_extension cairo_call_places_extension; // call_places.h is for C on the layer (own.h)
*/
import "C"

func init() {
	registerC(&C.cairo_call_places_extension)
}
