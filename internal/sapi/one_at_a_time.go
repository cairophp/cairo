package sapi

/*
#include "extension.h"
extern const cairo_extension cairo_one_at_a_time;
*/
import "C"

func init() {
	registerC(&C.cairo_one_at_a_time)
}
