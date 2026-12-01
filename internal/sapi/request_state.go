package sapi

/*
#include "request_state.h"
*/
import "C"

// What PHP keeps for a request (its session, a random seed, the time limit)
// is ended or refused in C (request_state.c); request_state.php calls it
// as a thread starts to serve and after each isolated request.
func init() {
	registerC(&C.cairo_request_state)
	registerPHP("request_state.php")
}
