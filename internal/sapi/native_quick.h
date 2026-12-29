#ifndef CAIRO_NATIVE_QUICK_H
#define CAIRO_NATIVE_QUICK_H

#include <php.h>
#include <zend_smart_str.h>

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
	char *far;  // out, of a call with numbers alone: a failure longer than the room, in C memory that the caller frees
} cairo_native_call;

// Most results are a few bytes: one that fits in this much room on the
// caller's stack costs no memory of its own. A longer one is written into
// memory of Go's that grows as it is written and is then copied for C to
// free: with room for 4 KiB, a list of 55 rows cost a third more a row than
// one of 40.
#define CAIRO_NATIVE_ROOM 16384

// What the two ways into a native function share: Cairo\Native::call()
// and the function's own PHP function (native_direct.c).

// The buffer this thread keeps for a call's arguments, taken out of the
// thread's slot for the length of the call, and given back.
// take() moves it into buf, which is empty, and give() takes it back from
// there or frees it: buf is empty afterwards either way.
void cairo_native_take(smart_str *buf);
void cairo_native_give(smart_str *buf);

// Runs quick function id with the arguments packed in buf and makes
// return_value of its answer, or throws.
void cairo_native_run(int id, smart_str *buf, zval *return_value);

// Calls Cairo\Native::later($name, $args): a function that a fiber waits
// for. native is the class that call() was called on, or NULL.
void cairo_native_later(zend_class_entry *native, zend_string *name, zval *args, zval *return_value);

// Throws the Cairo\NativeException of a failure: its kind, a zero byte
// and its message, len bytes.
void cairo_native_throw(const char *text, size_t len);

#endif
