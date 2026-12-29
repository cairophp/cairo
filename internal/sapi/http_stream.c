// The streamed answer of an HTTP request, on its way from PHP to Go.
//
// A piece of the body is one call into Go, which queues it for the
// goroutine that writes to the client (cairo_http_send).
//
// Code that answers with echo (classic PHP in isolated mode, a framework's
// streamed response) has its output taken here, per fiber: what PHP writes
// and no output buffer holds comes to the SAPI module, which asks the
// extensions (output), and a fiber that is being captured keeps it until
// flush() or until it has grown large. Then Cairo\Internal\HttpOutput::drain()
// sends it, and may wait there for a slow client: that is the fiber's wait,
// in the middle of its echo.
//
// In fiber mode a handler is not asked first: what it writes is its page
// from the first echo on (cairo_request_takes_output()), and a request that
// writes nothing pays for nothing.

#include <limits.h>
#include <stdlib.h>

#include <php.h>
#include <SAPI.h>
#include <zend_fibers.h>
#include <zend_smart_str.h>

#include "extension.h"
#include "fiber_request.h"
#include "fibers.h"
#include "http_stream.h"
#include "_cgo_export.h"
#include "own.h"

typedef struct {
	text_slot held;
	size_t drain_at;   // what it holds before it is sent
	bool draining;
	bool page;         // begun by the first echo of a handler in fiber mode
	bool sent;         // the head of that page is with the client
} capture;

// What a page holds before it streams, as a classic answer does
// (HttpOutput::CLASSIC_HOLD): one that fits goes whole, with its length.
#define PAGE_HOLD (1 << 20)

// The captures of this thread, by the fiber whose request's code runs
// (cairo_fiber_owner()): memory of the thread's PHP
// request, in a table that owns them, so a capture that leaves the table is
// freed with what it held. PHP's main context is a classic request's, which
// runs on the thread's own stack.
REQUEST_PTR(HashTable *, captures);

static void capture_end(zval *slot)
{
	capture *c = Z_PTR_P(slot);
	text_drop(&c->held);
	mem_drop(c);
}

static capture *capture_of_fiber(void)
{
	if (captures == NULL) {
		return NULL;
	}
	return zend_hash_index_find_ptr(captures, (zend_ulong)(uintptr_t)cairo_fiber_owner());
}

static capture *capture_begin(size_t drain_at)
{
	if (captures == NULL) {
		table_new(&captures, 8, capture_end);
	}
	OWN_MEM(capture, made);
	mem_new_zeroed(made, 1);
	capture *c = zend_hash_index_add_new_ptr(captures, (zend_ulong)(uintptr_t)cairo_fiber_owner(), mem_give(made));
	c->drain_at = drain_at;
	return c;
}

// The running handler's page, begun here with its first output; NULL where
// what is written is no page.
static capture *page_of_fiber(void)
{
	capture *c = capture_of_fiber();
	if (c == NULL && cairo_request_takes_output()) {
		c = capture_begin(PAGE_HOLD);
		c->page = true;
	}
	return c;
}

static void drain(capture *c)
{
	if (c->draining) {
		return;
	}
	c->draining = true;
	c->sent = true;
	OWN_VAL(ret);
	own_call_no_args("Cairo\\Internal\\HttpOutput::drain", &ret);
	// The fiber may have waited in there, but only it ends its capture.
	c->draining = false;
}

static void take(capture *c, zval *return_value)
{
	if (c == NULL) {
		RETURN_EMPTY_STRING();
	}
	OWN_STR(held);
	str_new(&held, smart_str_extract, text_of(&c->held));
	val_set_str(return_value, &held);
}

static bool cairo_http_output(const char *str, size_t len)
{
	capture *c = page_of_fiber();
	if (c == NULL) {
		if (cairo_request_begun()) {
			SG(headers_sent) = 0;   // the server's output has none
		}
		return false;
	}
	smart_str_appendl(text_of(&c->held), str, len);
	if (text_len(&c->held) >= c->drain_at) {
		drain(c);
	}
	if (c->page && !c->sent) {
		// PHP noted that the headers left with this output. They are here
		// until the page streams, so header() goes on working, as it does
		// under PHP-FPM while its output buffer holds the page.
		SG(headers_sent) = 0;
	}
	return true;
}

// flush(). A handler that wrote nothing but set a header or a status begins
// its answer with it, as in PHP; one that did neither has none to begin, and
// may still return a Response.
static void cairo_http_flush(void)
{
	capture *c = capture_of_fiber();
	if (c == NULL && cairo_request_set_head()) {
		c = page_of_fiber();
	}
	if (c == NULL) {
		return;
	}
	drain(c);
	if (c->page) {
		SG(headers_sent) = 1;
	}
}

bool cairo_http_wrote(void)
{
	return capture_of_fiber() != NULL;
}

bool cairo_http_page_end(zval *text)
{
	capture *c = capture_of_fiber();
	if (c == NULL || !c->page) {
		return false;
	}
	take(c, text);
	zend_hash_index_del(captures, (zend_ulong)(uintptr_t)cairo_fiber_owner());
	return true;
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_http_capture, 0, 0, 1)
	ZEND_ARG_INFO(0, on)
	ZEND_ARG_INFO(0, drain_at)
ZEND_END_ARG_INFO()

// cairo_http_capture(bool $on, int $drainAt = 8192): string begins or ends
// taking the output of the running fiber (or of the thread's own stack),
// which is sent once it holds $drainAt bytes, and returns what it still
// held. PHP's own note that
// headers were sent ends with it, in both directions: the thread's PHP
// request never ends, and the next answer has headers of its own.
static PHP_FUNCTION(cairo_http_capture)
{
	bool on;
	zend_long drain_at = 8192;
	ZEND_PARSE_PARAMETERS_START(1, 2)
		Z_PARAM_BOOL(on)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(drain_at)
	ZEND_PARSE_PARAMETERS_END();
	if (drain_at < 1) {
		zend_argument_value_error(2, "must be positive");
		RETURN_THROWS();
	}
	SG(headers_sent) = 0;
	capture *c = capture_of_fiber();
	if (!on) {
		take(c, return_value);
		if (c != NULL) {
			zend_hash_index_del(captures, (zend_ulong)(uintptr_t)cairo_fiber_owner());
		}
		return;
	}
	if (c == NULL) {
		c = capture_begin((size_t)drain_at);
	}
	c->drain_at = (size_t)drain_at;
	RETURN_EMPTY_STRING();
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_http_captured, 0, 0, 0)
ZEND_END_ARG_INFO()

// cairo_http_captured(): string takes what the running fiber's capture holds.
static PHP_FUNCTION(cairo_http_captured)
{
	ZEND_PARSE_PARAMETERS_NONE();
	take(capture_of_fiber(), return_value);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_http_send, 0, 0, 2)
	ZEND_ARG_INFO(0, stream)
	ZEND_ARG_INFO(0, bytes)
ZEND_END_ARG_INFO()

// cairo_http_send(int $stream, string $bytes): bool|int queues a piece of a
// streamed answer's body: true when it is queued, false when the queue is
// full (the Go operation http.stream.write then waits for room), -1 when
// the client is gone and -2 when the stream has ended.
static PHP_FUNCTION(cairo_http_send)
{
	zend_long stream;
	char *bytes;
	size_t len;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_LONG(stream)
		Z_PARAM_STRING(bytes, len)
	ZEND_PARSE_PARAMETERS_END();
	if (len > INT_MAX) {
		zend_value_error("cairo_http_send(): the piece is larger than 2 GB");
		RETURN_THROWS();
	}
	int queued = goHTTPSend(stream, bytes, (int)len);
	if (queued < 0) {
		RETURN_LONG(queued);
	}
	RETURN_BOOL(queued);
}

static const zend_function_entry cairo_http_stream_functions[] = {
	PHP_FE(cairo_http_capture, arginfo_cairo_http_capture)
	PHP_FE(cairo_http_captured, arginfo_cairo_http_captured)
	PHP_FE(cairo_http_send, arginfo_cairo_http_send)
	PHP_FE_END
};

// The request shuts down: a capture that its fiber did not end is freed
// with what it held, and output from here on is PHP's.
static void cairo_http_request_shutdown(void)
{
	if (CG(unclean_shutdown)) {
		return;
	}
	table_drop(&captures);
}

const cairo_extension cairo_http_stream = {
	.request_shutdown = cairo_http_request_shutdown,
	.output = cairo_http_output,
	.flush = cairo_http_flush,
	.functions = cairo_http_stream_functions,
};
