// What PHP sends on a gRPC stream, on its way to Go: the replies of a
// streaming method it serves, and the requests of a stream it opened as a
// client.

#include <limits.h>
#include <stdlib.h>

#include <php.h>
#include <zend_smart_str.h>

#include "extension.h"
#include "grpc_stream.h"
#include "wire.h"
#include "_cgo_export.h"
#include "own.h"

// unsafe: each writes the text of a failure as a C.CString() for its caller
// to free, or leaves the place as it is (grpcsend.go).
FILLS_LIBC(goGrpcSend);
FILLS_LIBC(goGrpcClientSend);

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_grpc_send, 0, 0, 2)
	ZEND_ARG_INFO(0, stream)
	ZEND_ARG_INFO(0, message)
ZEND_END_ARG_INFO()

// A stream has many messages, so sending one is one call into Go with the
// message in internal/wire's form and nothing to decode on the way back:
// true when it is queued, false when the queue is full (a Go operation then
// waits for room), or [code, text] when the stream or the message failed.

// The arguments of such a call: the stream, and the message as it goes to
// Go. false: an exception is pending.
static bool to_send(INTERNAL_FUNCTION_PARAMETERS, zend_long *stream, smart_str *encoded)
{
	zval *message;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_LONG(*stream)
		Z_PARAM_ZVAL(message)
	ZEND_PARSE_PARAMETERS_END_EX(return false);
	if (cairo_wire_encode_value(message, encoded) == FAILURE) {
		return false;
	}
	if (smart_str_get_len(encoded) > INT_MAX) {
		zend_value_error("%s(): the message is larger than 2 GB", get_active_function_name());
		return false;
	}
	return true;
}

// What Go answered, as the call returns it.
static void sent(zval *return_value, int code, const char *error)
{
	if (error == NULL) {
		RETURN_BOOL(code);
	}
	array_init_size(return_value, 2);
	add_next_index_long(return_value, code);
	add_next_index_string(return_value, error);
}

// cairo_grpc_send(int $stream, mixed $message): bool|array queues one reply
// of the streaming method that PHP is serving (grpc.server.send waits for
// room).
static PHP_FUNCTION(cairo_grpc_send)
{
	zend_long stream;
	OWN_TEXT(encoded);
	if (!to_send(INTERNAL_FUNCTION_PARAM_PASSTHRU, &stream, text_of(&encoded))) {
		RETURN_THROWS();
	}
	OWN_LIBC(char, error);
	int code = goGrpcSend(stream, text_span_int(&encoded), libc_out(error, goGrpcSend));
	sent(return_value, code, libc_of(error));
}

// cairo_grpc_client_send(int $stream, mixed $message): bool|array queues
// one request of a stream that PHP opened as a client (grpc.stream.send
// waits for room).
static PHP_FUNCTION(cairo_grpc_client_send)
{
	zend_long stream;
	OWN_TEXT(encoded);
	if (!to_send(INTERNAL_FUNCTION_PARAM_PASSTHRU, &stream, text_of(&encoded))) {
		RETURN_THROWS();
	}
	OWN_LIBC(char, error);
	int code = goGrpcClientSend(stream, text_span_int(&encoded), libc_out(error, goGrpcClientSend));
	sent(return_value, code, libc_of(error));
}

static const zend_function_entry cairo_grpc_stream_functions[] = {
	PHP_FE(cairo_grpc_send, arginfo_cairo_grpc_send)
	PHP_FE(cairo_grpc_client_send, arginfo_cairo_grpc_send)
	PHP_FE_END
};

const cairo_extension cairo_grpc_stream = {.functions = cairo_grpc_stream_functions};
