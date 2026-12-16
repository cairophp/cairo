// Native functions of a library in Rust (rust/cairo). The library has one
// symbol, which is given Cairo's side as a table of functions and
// registers its own; a call hands it a cairo_call, which it reads its
// arguments from and answers once. A quick function is called from here
// on the PHP thread, with no Go on the way, and one that waits by Go, on
// a thread of Go's (native_rust.go).

#include <limits.h>
#include <stdlib.h>
#include <string.h>

#include "native_rust.h"

void goRustCall(int64_t ctx, char *name, size_t name_len, char *args, size_t args_len, cairo_rust_take take, void *into);

#define MAX_NAME 64          // funcs.MaxName
#define MAX_KIND 64          // the longest kind of a failure
#define MAX_TYPE 256         // what is kept of a Rust type's name
#define MAX_DESCRIPTION 4096 // more than 32 parameters with the longest names
#define MAX_FUNCTIONS 4096

struct cairo_call {
	const char *args;
	size_t args_len;
	char *room; // where an answer of up to size bytes goes
	size_t size;
	char *far;  // an answer that is longer, in C memory
	size_t len;
	int failed;
	int answered;
	int64_t deadline_ns;
	const int32_t *done;
	int64_t ctx;
};

// Written while the library's init runs, before any thread calls, and
// only read afterwards.
static cairo_rust_fn *fns;
static int count, refused;
static int loading;

static int host_enroll(const cairo_rust_fn *f)
{
	if (!loading) {
		return -1; // the table is read by every thread from here on
	}
	// A function that the server starts and a route are none of PHP's
	// functions: they have no parameters.
	int other = f != NULL && (f->flags & (CAIRO_RUST_START | CAIRO_RUST_ROUTE));
	int described = f != NULL && (other ? (f->flags == CAIRO_RUST_START || f->flags == CAIRO_RUST_ROUTE) && f->scalars == NULL
	                                    : f->params != NULL && f->params_len >= 2 && f->params_len <= MAX_DESCRIPTION);
	if (!described || f->run == NULL || f->name == NULL || f->name_len == 0 || f->name_len > MAX_NAME ||
	    count == MAX_FUNCTIONS) {
		refused++;
		return -1;
	}
	cairo_rust_fn *grown = realloc(fns, ((size_t)count + 1) * sizeof(*fns));
	if (grown == NULL) {
		refused++;
		return -1;
	}
	fns = grown;
	fns[count] = *f;
	if (fns[count].input == NULL || fns[count].input_len > MAX_TYPE) {
		fns[count].input_len = fns[count].input == NULL ? 0 : MAX_TYPE;
	}
	if (fns[count].output == NULL || fns[count].output_len > MAX_TYPE) {
		fns[count].output_len = fns[count].output == NULL ? 0 : MAX_TYPE;
	}
	count++;
	return 0;
}

static const uint8_t *host_args(cairo_call *c, size_t *len)
{
	*len = c->args_len;
	return (const uint8_t *)c->args;
}

// Where the call's answer of len bytes goes: the room, or C memory when
// it is longer. NULL for a call that has its answer: the first one counts.
static char *place(cairo_call *c, size_t len)
{
	static const char none[] = "internal\0cairo: no memory for the answer of a native function";
	if (c->answered) {
		return NULL;
	}
	c->answered = 1;
	c->len = len;
	if (len <= c->size) {
		return c->room;
	}
	if (len <= INT_MAX && (c->far = malloc(len)) != NULL) {
		return c->far;
	}
	c->failed = 1;
	c->len = sizeof(none) - 1 < c->size ? sizeof(none) - 1 : c->size;
	memcpy(c->room, none, c->len);
	return NULL;
}

static void host_reply(cairo_call *c, const uint8_t *bytes, size_t len)
{
	char *to = place(c, len);
	if (to != NULL && len > 0) {
		memcpy(to, bytes, len);
	}
}

static void host_fail(cairo_call *c, const uint8_t *kind, size_t kind_len, const uint8_t *message, size_t message_len)
{
	// The kind ends at the first zero byte of the answer, so it has none.
	const uint8_t *zero = kind_len > 0 ? memchr(kind, 0, kind_len) : NULL;
	if (zero != NULL) {
		kind_len = (size_t)(zero - kind);
	}
	if (kind_len > MAX_KIND) {
		kind_len = MAX_KIND;
	}
	if (kind_len == 0) {
		kind = (const uint8_t *)"error";
		kind_len = 5;
	}
	if (message_len > INT_MAX) {
		message_len = 0;
	}
	char *to = place(c, kind_len + 1 + message_len);
	if (to == NULL) {
		return;
	}
	c->failed = 1;
	memcpy(to, kind, kind_len);
	to[kind_len] = 0;
	if (message_len > 0) {
		memcpy(to + kind_len + 1, message, message_len);
	}
}

static int64_t host_deadline(cairo_call *c)
{
	return c->deadline_ns;
}

static int host_done(cairo_call *c)
{
	return c->done != NULL && __atomic_load_n(c->done, __ATOMIC_RELAXED) != 0;
}

// A call of a PHP handler from inside a call: Go makes it, under the
// context that it finds by the call's number, and answers every call.
static void host_call(cairo_call *c, const uint8_t *name, size_t name_len, const uint8_t *args, size_t args_len,
                      cairo_rust_take take, void *into)
{
	static const char unnamed[] = "unknown_handler\0no handler has a name of that length";
	static const char longer[] = "arguments\0the arguments of a handler are 2 GiB at most";
	if (take == NULL) {
		return;
	}
	if (name == NULL || name_len == 0 || name_len > MAX_NAME) {
		take(into, 1, (const uint8_t *)unnamed, sizeof(unnamed) - 1);
	} else if (args == NULL || args_len > INT_MAX) {
		take(into, 1, (const uint8_t *)longer, sizeof(longer) - 1);
	} else {
		// A call with no context has the number 0, which Go refuses.
		goRustCall(c != NULL ? c->ctx : 0, (char *)name, name_len, (char *)args, args_len, take, into);
	}
}

void cairo_rust_taken(cairo_rust_take take, void *into, int failed, const char *bytes, size_t len)
{
	take(into, failed, (const uint8_t *)bytes, len);
}

uint32_t cairo_rust_load(cairo_rust_init_fn init, uint32_t wire, int *out_refused)
{
	static cairo_host host;
	host = (cairo_host){CAIRO_RUST_ABI, wire, host_enroll, host_args, host_reply, host_fail, host_deadline, host_done, host_call};
	loading = 1;
	uint32_t abi = init(&host);
	loading = 0;
	*out_refused = refused;
	return abi;
}

int cairo_rust_count(void)
{
	return count;
}

const cairo_rust_fn *cairo_rust_at(int i)
{
	return i >= 0 && i < count ? &fns[i] : NULL;
}

static void failed(cairo_call *c, const char *kind, const char *message)
{
	host_fail(c, (const uint8_t *)kind, strlen(kind), (const uint8_t *)message, strlen(message));
}

// One call of function i. A call always has an answer afterwards.
static void run(int i, int scalars, cairo_call *c)
{
	const cairo_rust_fn *f = cairo_rust_at(i);
	cairo_rust_run fn = f == NULL ? NULL : scalars ? f->scalars : f->run;
	if (fn == NULL) {
		failed(c, "unknown", "this binary has no native function of that number");
		return;
	}
	fn(c);
	if (!c->answered) {
		failed(c, "internal", "cairo: a native function gave no answer");
	}
}

char *cairo_rust_quick(int i, cairo_native_call *call)
{
	cairo_call c = {.args = call->args, .args_len = (size_t)call->args_len, .room = call->room, .size = (size_t)call->size};
	run(i, 0, &c);
	call->len = (int)c.len;
	call->failed = c.failed;
	return c.far;
}

uint64_t cairo_rust_scalars(int i, const uint64_t *slots, int n, cairo_native_call *call)
{
	cairo_call c = {.args = (const char *)slots, .args_len = (size_t)n * sizeof(*slots), .room = call->room, .size = (size_t)call->size};
	run(i, 1, &c);
	uint64_t bits = 0;
	if (!c.failed && c.far == NULL && c.len == sizeof(bits)) {
		memcpy(&bits, c.room, sizeof(bits));
		return bits;
	}
	if (!c.failed) {
		// A result that is not eight bytes: nothing the crate writes.
		free(c.far);
		c = (cairo_call){.room = call->room, .size = (size_t)call->size};
		failed(&c, "internal", "cairo: a native function answered numbers with something else");
	}
	call->failed = 1;
	call->len = (int)c.len;
	call->far = c.far;
	return 0;
}

cairo_rust_out cairo_rust_call(int i, cairo_rust_in in)
{
	cairo_call c = {.args = in.args, .args_len = in.args_len, .room = in.room, .size = in.size, .deadline_ns = in.deadline_ns, .done = in.done, .ctx = in.ctx};
	run(i, in.scalars, &c);
	return (cairo_rust_out){c.far, c.len, c.failed};
}
