package sapi

/*
#include "go_paths.h"
*/
import "C"

// The file names that PHP code gives and Go opens (go_paths.c): a goroutine
// has neither the directory that the PHP thread's code is in nor
// open_basedir, so the PHP thread makes each name absolute and checks it
// before it crosses.
func init() {
	registerC(&C.cairo_go_paths)
}
