// php://input. Cairo's SAPI reads no body: Go hands it to PHP in the
// request's event. See http_input.h.

#include <php.h>
#include <SAPI.h>
#include <php_memory_streams.h>

#include "http_input.h"
#include "own.h"

REQUEST_VALS(body, 1);   // the running request's, for a handler; none: PHP's own php://input

static const php_stream_wrapper_ops *php_ops;   // of PHP's php:// wrapper
static php_stream_wrapper_ops input_ops;
static php_stream_wrapper input_wrapper;

// Opens php://input on the body of the running request, whose bytes are not
// copied, and any other name of php:// as PHP does.
static php_stream *open_php(php_stream_wrapper *wrapper, const char *path, const char *mode, int options,
	zend_string **opened_path, php_stream_context *context STREAMS_DC)
{
	const char *name = strncasecmp(path, "php://", 6) == 0 ? path + 6 : path;
	if (Z_TYPE(body[0]) == IS_STRING && SG(request_info).request_body == NULL && !(options & STREAM_OPEN_FOR_INCLUDE)
			&& strcasecmp(name, "input") == 0) {
		return php_stream_memory_open(TEMP_STREAM_READONLY, Z_STR(body[0]));
	}
	return php_ops->stream_opener(wrapper, path, mode, options, opened_path, context STREAMS_REL_CC);
}

// Before any PHP thread exists: a thread copies the table when the app
// changes it.
static void startup(void)
{
	HashTable *wrappers = php_stream_get_url_stream_wrappers_hash_global();
	const php_stream_wrapper *own = zend_hash_str_find_ptr(wrappers, ZEND_STRL("php"));
	if (own == NULL) {
		return;
	}
	php_ops = own->wops;
	input_ops = *own->wops;
	input_ops.stream_opener = open_php;
	input_wrapper = *own;
	input_wrapper.wops = &input_ops;
	zend_hash_str_update_ptr(wrappers, ZEND_STRL("php"), &input_wrapper);
}

void cairo_http_body_exchange(zval *other)
{
	val_swap(&body[0], other);
}

void cairo_http_body_end(void)
{
	val_drop(&body[0]);
}

// cairo_http_body(string $body): void
// The body that php://input reads from here on, in a handler of isolated or
// classic mode. A request of fiber mode has its own (fiber_request.c).
static PHP_FUNCTION(cairo_http_body)
{
	zend_string *with;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(with)
	ZEND_PARSE_PARAMETERS_END();
	val_drop(&body[0]);
	val_set_str_shared(&body[0], with);
}

// cairo_http_input(string $body): void
// The body that php://input reads in this PHP request, which has not read
// one yet: classic mode has a PHP request for each request.
PHP_FUNCTION(cairo_http_input)
{
	zend_string *body;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(body)
	ZEND_PARSE_PARAMETERS_END();
	// A stream that php://input opened has this one: it is not replaced.
	if (SG(request_info).request_body != NULL) {
		zend_throw_error(NULL, "cairo_http_input(): this PHP request has its body already");
		RETURN_THROWS();
	}
	php_stream *s = php_stream_temp_create_ex(TEMP_STREAM_DEFAULT, SAPI_POST_BLOCK_SIZE, PG(upload_tmp_dir));
	if (s == NULL) {
		zend_throw_error(NULL, "cairo_http_input(): cannot hold the body");
		RETURN_THROWS();
	}
	if (php_stream_write(s, ZSTR_VAL(body), ZSTR_LEN(body)) != (ssize_t)ZSTR_LEN(body)) {
		php_stream_close(s);
		zend_throw_error(NULL, "cairo_http_input(): cannot hold the body");
		RETURN_THROWS();
	}
	SG(request_info).request_body = s;
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_http_input, 0, 0, 1)
	ZEND_ARG_INFO(0, body)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_http_body, 0, 0, 1)
	ZEND_ARG_INFO(0, body)
ZEND_END_ARG_INFO()

static const zend_function_entry cairo_http_input_functions[] = {
	PHP_FE(cairo_http_body, arginfo_cairo_http_body)
	PHP_FE(cairo_http_input, arginfo_cairo_http_input)
	PHP_FE_END
};

static void request_shutdown(void)
{
	if (!CG(unclean_shutdown)) {
		cairo_http_body_end();
	}
}

const cairo_extension cairo_http_input = {
	.startup = startup,
	.request_shutdown = request_shutdown,
	.functions = cairo_http_input_functions,
};
