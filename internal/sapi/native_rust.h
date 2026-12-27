#ifndef CAIRO_NATIVE_RUST_H
#define CAIRO_NATIVE_RUST_H

#include <stddef.h>
#include <stdint.h>

#include "native_quick.h"

// The boundary to a library in Rust that is linked into the binary: the
// crate in rust/cairo, whose src/sys.rs has these types as Rust sees
// them. Keep the two in sync, and raise the number with every change.
#define CAIRO_RUST_ABI 3

// A function runs on the PHP thread that calls it.
#define CAIRO_RUST_QUICK 1

// No function of PHP's: the server runs it once it has started, with no
// arguments and no result.
#define CAIRO_RUST_START 2

// No function of PHP's: an HTTP route that the function answers, with the
// request in its arguments and the response as its result (route.rs).
#define CAIRO_RUST_ROUTE 4

// One call, as the library sees it: a name for what it hands back to the
// host's functions.
typedef struct cairo_call cairo_call;

typedef void (*cairo_rust_run)(cairo_call *);

// What takes the answer of a PHP handler: a result, or a failure as its
// kind, a zero byte and its message. The bytes are read before it returns.
typedef void (*cairo_rust_take)(void *into, int failed, const uint8_t *bytes, size_t len);

// A function as the library registers it. What it points to lives as
// long as the process.
typedef struct cairo_rust_fn {
	const char *name;
	size_t name_len;
	const char *input; // the Rust types of the argument and the result
	size_t input_len;
	const char *output;
	size_t output_len;
	const uint8_t *params; // the PHP function's parameters and result
	size_t params_len;
	uint32_t flags;         // CAIRO_RUST_QUICK, CAIRO_RUST_START, CAIRO_RUST_ROUTE, or 0 for one that waits
	cairo_rust_run run;     // a call with its arguments in internal/wire's form
	cairo_rust_run scalars; // a call with numbers alone, or NULL
} cairo_rust_fn;

// What Cairo hands the library: its functions as a table, and not as
// symbols the library imports, so that a library links wherever it is
// tested, without Cairo.
typedef struct cairo_host {
	uint32_t abi;  // CAIRO_RUST_ABI: nothing behind it is read when it is another
	uint32_t wire; // wire.Version
	int (*enroll)(const cairo_rust_fn *);
	const uint8_t *(*args)(cairo_call *, size_t *len);
	void (*reply)(cairo_call *, const uint8_t *bytes, size_t len);
	void (*fail)(cairo_call *, const uint8_t *kind, size_t kind_len, const uint8_t *message, size_t message_len);
	int64_t (*deadline_ns)(cairo_call *);
	int (*done)(cairo_call *);
	// Calls the PHP handler of a name under the call's context and hands
	// its answer to take, once, before it returns.
	void (*call_php)(cairo_call *, const uint8_t *name, size_t name_len, const uint8_t *args, size_t args_len,
	                 cairo_rust_take take, void *into);
} cairo_host;

// The one symbol of a library: it registers its functions with the
// table's enroll and returns the number of the boundary it was built for.
typedef uint32_t (*cairo_rust_init_fn)(const cairo_host *);

// Runs the library's init. Once, before the engine starts. Returns the
// library's number of the boundary; refused is how many functions were
// not taken.
uint32_t cairo_rust_load(cairo_rust_init_fn init, uint32_t wire, int *refused);

// The functions that were registered.
int cairo_rust_count(void);
const cairo_rust_fn *cairo_rust_at(int i);

// A quick function called from the PHP thread, with no Go on the way.
// Both answer as their counterparts in Go do (goNativeQuick,
// goNativeScalars).
char *cairo_rust_quick(int i, cairo_native_call *call);
uint64_t cairo_rust_scalars(int i, const uint64_t *slots, int n, cairo_native_call *call);

// A call that Go makes: of a function that waits, on a thread of Go's.
typedef struct cairo_rust_in {
	const char *args;
	size_t args_len;
	char *room; // where an answer of up to size bytes is written
	size_t size;
	int64_t deadline;     // the tick of CLOCK_MONOTONIC at which the call's context ends, 0 for never
	const int32_t *done;  // set once the context has ended, or NULL
	int64_t ctx;          // how Go finds the call's context again (rustContext), 0 for none
	int scalars;          // the arguments are numbers alone, eight bytes each
} cairo_rust_in;

typedef struct cairo_rust_out {
	char *far;  // an answer longer than the room, in C memory that the caller frees
	size_t len; // the answer's length
	int failed; // the answer is a failure: its kind, a zero byte, its message
} cairo_rust_out;

cairo_rust_out cairo_rust_call(int i, cairo_rust_in in);

// Hands an answer that Go has to the library's take.
void cairo_rust_taken(cairo_rust_take take, void *into, int failed, const char *bytes, size_t len);

#endif
