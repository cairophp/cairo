package sapi

/*
#include "nonblock.h"
*/
import "C"

// PROTOTYPE: the waits of any listed extension suspend only its fiber
// (nonblock.c); the list is hooks.php's and App::nonBlocking()'s.
func init() {
	registerC(&C.cairo_nonblock)
}
