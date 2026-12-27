package sapi

// #include "set_and_restore.h"
import "C"

func init() {
	registerC(&C.cairo_set_and_restore)
}
