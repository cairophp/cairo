package sapi

/*
#include "pdo_persistent.h"
*/
import "C"

// PDO's persistent connections where a thread's requests run at the same
// time (pdo_persistent.c): every PDO constructor goes through it
// (pdo_pgsql_defaults.c wraps them).
func init() {
	registerC(&C.cairo_pdo_persistent)
}
