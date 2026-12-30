package sapi

/*
#include "extension.h"
extern const cairo_extension cairo_sapi_name;
*/
import "C"

// PHP_SAPI in a program and in a script that it serves (sapi_name.c):
// request_state.php and Scripts::runScript() call it.
func init() {
	registerC(&C.cairo_sapi_name)
}
