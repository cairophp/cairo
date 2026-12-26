package sapi

/*
#include "datadog.h"
*/
import "C"

// Datadog's tracer in fiber and isolated mode (php/datadog.php): a trace
// for each request and its tasks, made with the tracer's own hooks where
// the extension is loaded. Its settings for such a thread are set in C
// (datadog.c).
func init() {
	registerC(&C.cairo_datadog)
	registerPHP("datadog.php")
}
