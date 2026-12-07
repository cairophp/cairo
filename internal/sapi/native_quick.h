#ifndef CAIRO_NATIVE_QUICK_H
#define CAIRO_NATIVE_QUICK_H

#include "extension.h"

// Cairo\Native::call() for the native functions that run on the calling
// PHP thread; native_quick.go adds it to the SAPI module.
extern const cairo_extension cairo_native_quick;

// One call of a quick function, as C hands it to Go (goNativeQuick).
typedef struct cairo_native_call {
	const char *args; // what PHP passed, in internal/wire's form: read where it is, and only during the call
	int args_len;
	char *room; // where an answer of up to size bytes is written
	int size;
	int len;    // out: the answer's length
	int failed; // out: the answer is a failure: its kind, a zero byte, its message
} cairo_native_call;

#endif
