package sapi

/*
#include "server_vars.h"
*/
import "C"

// $_SERVER for a request that Cairo's PHP builds the superglobals of
// (server_vars.c): cairo_server_vars(), called by Superglobals::build().
func init() {
	registerC(&C.cairo_server_vars_extension)
}
