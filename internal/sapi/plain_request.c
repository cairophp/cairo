// The scripts of cairo serve on a folder or a plain script (php/plain.php)
// as PHP's own SAPI requests, the way PHP-FPM serves them: the thread takes
// the call in C (cserve.h in internal/core), PHP's startup fills $_GET,
// $_POST, $_COOKIE and $_FILES from SG(request_info) and these callbacks,
// $_SERVER is registered here, and what the script writes and the headers
// it sets become the answer (plain_answer.c). No PHP of Cairo's runs around
// the script.

#include <php.h>
#include <php_main.h>
#include <php_output.h>
#include <php_variables.h>
#include <SAPI.h>
#include <zend_exceptions.h>
#include <zend_smart_str.h>
#include <ext/standard/basic_functions.h>

#include "env_hook.h"
#include "extension.h"
#include "plain_answer.h"
#include "sapi_name.h"
#include "plain_request.h"
#include "server_vars.h"
#include "wire.h"
#include "own.h"

REQUEST_FLAG(serving);           // a request of this server runs on the thread
static __thread int64_t call;
REQUEST_VALS(ev, 1);             // the call's event (internal/wire, decoded)
REQUEST_VALS(headers, 1);        // its headers, for what PHP reads as the request starts
REQUEST_PTR(HashTable *, script);
REQUEST_PTR(const char *, cookie);
static __thread size_t posted;   // what read_post gave of the body

// The first value of request header name (Go has it canonical), or NULL.
static const char *header(const char *name)
{
	zval *list = Z_TYPE_P(headers) == IS_ARRAY ? cairo_event_field(Z_ARRVAL_P(headers), name) : NULL;
	zval *first = list != NULL && Z_TYPE_P(list) == IS_ARRAY ? zend_hash_index_find(Z_ARRVAL_P(list), 0) : NULL;
	return first != NULL && Z_TYPE_P(first) == IS_STRING ? Z_STRVAL_P(first) : NULL;
}

// What PHP takes as a char * of a request and only reads.
static char *read_by_php(const char *text)
{
	// unsafe: PHP parses a copy of a request's query string and of its
	// cookies and reads its URI: it writes to none, and they stay the event's.
	return unsafe_not_const(text);
}

// The request info that PHP's startup reads, as PHP-FPM sets it.
static void request_info(void)
{
	HashTable *e = Z_ARRVAL_P(ev);
	size_t n;
	SG(request_info).request_method = cairo_event_str(e, "method", &n);
	SG(request_info).query_string = read_by_php(cairo_event_str(e, "query", &n));
	SG(request_info).request_uri = read_by_php(cairo_event_str(e, "path", &n));
	SG(request_info).content_type = header("Content-Type");
	cairo_event_str(e, "body", &n);
	SG(request_info).content_length = (zend_long)n;   // what Go read, as nginx gives PHP-FPM
	cookie = header("Cookie");
	php_handle_auth_data(header("Authorization"));
	SG(sapi_headers).http_response_code = 200;   // PHP's startup leaves the last request's
}

// The deadline of the call, which Go tells as a tick of the clock that the
// hooks and the hard stop read (wire.Event).
static void deadline(void)
{
	zval *at = cairo_event_field(Z_ARRVAL_P(ev), "deadline");
	if (at != NULL && Z_TYPE_P(at) == IS_LONG && Z_LVAL_P(at) > 0) {
		cairo_stack_set_deadline(Z_LVAL_P(at));
	}
}

bool cairo_plain_serving(void)
{
	return serving;
}

static void begin(int64_t id, const char *event, size_t len)
{
	serving = true;
	call = id;
	cairo_plain_answer_begin(id);
	// Before the PHP request starts, where a fatal error has nowhere to
	// return to: an event past memory_limit is refused, not fatal.
	if (cairo_wire_decode_event(event, len, NULL, 0, ev) != SUCCESS || Z_TYPE_P(ev) != IS_ARRAY) {
		val_drop(ev);
		return;
	}
	zval *sc = cairo_event_field(Z_ARRVAL_P(ev), "script");
	script = sc != NULL && Z_TYPE_P(sc) == IS_ARRAY ? Z_ARRVAL_P(sc) : NULL;
	size_t n;
	const char *head = cairo_event_str(Z_ARRVAL_P(ev), "head", &n);
	if (script == NULL || cairo_wire_decode_event(head, n, NULL, 0, headers) != SUCCESS) {
		script = NULL;
		val_drop(ev);
		return;
	}
	request_info();
	deadline();
}

// $_SERVER with the keys a classic script had before (Superglobals::build()
// and Scripts::runScript()), in their order; PHP adds REQUEST_TIME and
// REQUEST_TIME_FLOAT, and PHP_AUTH_USER and PHP_AUTH_PW as PHP-FPM does.
static void server_vars(zval *arr)
{
	if (Z_TYPE_P(ev) != IS_ARRAY) {
		return;   // begin() refused the event
	}
	HashTable *event = Z_ARRVAL_P(ev);
	size_t n, nn, pin;
	const char *name = cairo_event_str(script, "name", &nn), *info = cairo_event_str(script, "path_info", &pin);
	cairo_server_vars_line(arr, event, name, nn, pin > 0 ? info : NULL, pin);
	bool https = cairo_server_vars_tls(arr, event);
	cairo_server_vars_peer(arr, event);
	const char *v = cairo_event_str(script, "file", &n);
	cairo_server_var(arr, "SCRIPT_FILENAME", v, n);
	cairo_server_var_joined(arr, "PHP_SELF", name, nn, "", info, pin);
	v = cairo_event_str(script, "root", &n);
	cairo_server_var(arr, "DOCUMENT_ROOT", v, n);
	v = cairo_event_str(script, "port", &n);
	cairo_server_var(arr, "SERVER_PORT", v, n);
	cairo_server_var(arr, "SERVER_SOFTWARE", "Cairo", 5);
	cairo_server_var(arr, "GATEWAY_INTERFACE", "CGI/1.1", 7);
	cairo_server_var(arr, "REQUEST_SCHEME", https ? "https" : "http", https ? 5 : 4);
}

static char *read_cookies(void)
{
	return read_by_php(cookie);
}

static size_t read_post(char *buf, size_t len)
{
	size_t n;
	const char *body = Z_TYPE_P(ev) == IS_ARRAY ? cairo_event_str(Z_ARRVAL_P(ev), "body", &n) : "";
	if (Z_TYPE_P(ev) != IS_ARRAY || posted >= n) {
		return 0;
	}
	size_t take = n - posted < len ? n - posted : len;
	memcpy(buf, body + posted, take);
	posted += take;
	return take;
}

// Runs Cairo's own PHP file name, as require does.
static void run_runtime_file(const char *name)
{
	char path[MAXPATHLEN];
	if (snprintf(path, sizeof(path), "%s/%s", cairo_runtime_files_dir(), name) >= (int)sizeof(path)) {
		return;
	}
	zend_file_handle fh;
	zend_stream_init_filename(&fh, path);
	OWN_MEM(zend_op_array, op);
	mem_made(op, zend_compile_file, &fh, ZEND_REQUIRE);
	zend_destroy_file_handle(&fh);
	if (mem_count(op) == 0) {
		return;
	}
	OWN_VAL(rv);
	zend_execute(&mem_at(op, 0), val_of(&rv));
	val_drop(&rv);
	destroy_op_array(&mem_at(op, 0));
}

static void clear_exit(void)
{
	if (EG(exception) != NULL && zend_is_unwind_exit(EG(exception))) {
		zend_clear_exception();
	}
}

// Runs the script as PHP-FPM runs a request's, up to what its shutdown does
// before the output goes (shutdown functions, destructors), and answers.
static void serve(void)
{
	if (Z_TYPE_P(ev) != IS_ARRAY) {
		cairo_plain_answer_text(500, "Internal Server Error\n");
		return;
	}
	size_t n;
	const char *file = cairo_event_str(script, "file", &n);
	// As Cairo's classic answer has it: not the header that PHP adds at
	// start, and the script's output in a buffer, so that header() works
	// after echo. The cookie of a session that session.auto_start began is
	// among the headers too, and stays.
	sapi_header_line powered = {.line = "X-Powered-By", .line_len = strlen("X-Powered-By")};
	sapi_header_op(SAPI_HEADER_DELETE, &powered);
	php_output_start_default();
	char dir[MAXPATHLEN];
	if (n < sizeof(dir)) {
		memcpy(dir, file, n + 1);
		dir[zend_dirname(dir, n)] = '\0';
		VCWD_CHDIR(dir);   // relative includes start where the script is
	}
	cairo_cgi_env_from(server_vars);   // getenv() and $_ENV have them, as under PHP-FPM
	run_runtime_file("plain_request.php");   // Cairo's functions
	cairo_sapi_name_of_script();
	zend_file_handle fh;
	zend_stream_init_filename(&fh, file);
	fh.primary_script = 1;
	php_execute_script(&fh);
	zend_destroy_file_handle(&fh);
	clear_exit();
	php_call_shutdown_functions();
	php_free_shutdown_functions();
	clear_exit();
	zend_call_destructors();
	clear_exit();
	// Each in a try, as PHP's own shutdown has them: a buffer's callback
	// that throws, or memory that runs out again for a page that reached
	// its limit, ends that step and not the answer.
	zend_try {
		php_output_end_all();
	} zend_end_try();
	zend_try {
		cairo_plain_answer(true);
	} zend_end_try();
	clear_exit();
	cairo_plain_runtime_call("end");
}

// As the request shuts down, while its memory is still there: what PHP
// reads of the body from now on is none (sapi_deactivate).
static void request_shutdown(void)
{
	if (!serving) {
		return;
	}
	SG(post_read) = 1;
}

// The event goes after the last PHP code of the request, not as the module
// shuts down: a session's save handler runs after that, and the first
// mention of $_SERVER there builds it from the event (server_vars).
static void closed(void)
{
	cairo_plain_answer_closed();
	val_drop(ev);
	val_drop(headers);
	script = NULL;
	cookie = NULL;
}

// The PHP request has ended: nothing here points into its memory any more.
static void end(void)
{
	serving = false;
	call = 0;
	script = NULL;
	cookie = NULL;
	posted = 0;
	ZVAL_UNDEF(ev);
	ZVAL_UNDEF(headers);
	cairo_plain_answer_end();
	SG(request_info).request_method = NULL;
	SG(request_info).query_string = NULL;
	SG(request_info).request_uri = NULL;
	SG(request_info).content_type = NULL;
	SG(request_info).content_length = 0;
	SG(request_info).cookie_data = NULL;
}

// cairo_plain_call(): array{id: int, deadline: ?int, values: array}
// The call that the script served in C answers, for the runtime that it
// loads (php/plain_request.php).
static PHP_FUNCTION(cairo_plain_call)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (!serving || Z_TYPE_P(ev) != IS_ARRAY) {
		zend_throw_error(NULL, "cairo_plain_call(): no script is served in C");
		RETURN_THROWS();
	}
	array_init(return_value);
	add_assoc_long(return_value, "id", call);
	zval *v = cairo_event_field(Z_ARRVAL_P(ev), "deadline");
	if (v != NULL && Z_TYPE_P(v) == IS_LONG) {
		add_assoc_long(return_value, "deadline", Z_LVAL_P(v));
	} else {
		add_assoc_null(return_value, "deadline");
	}
	v = cairo_event_field(Z_ARRVAL_P(ev), "values");
	if (v != NULL && Z_TYPE_P(v) == IS_ARRAY) {
		arr_put_shared(return_value, "values", v);
	} else {
		OWN_VAL(none);
		array_init(val_of(&none));
		arr_put(return_value, "values", &none);
	}
}

// cairo_plain_time_limit(): int
// The seconds php.ini gives a script (max_execution_time), 0 for no limit.
// PHP's own setting is 0 on every thread here, so the core keeps what
// php.ini asked for under a name of its own (the forced settings of the
// core's forced_ini.c): nothing reads a file for it, which open_basedir
// would refuse, and no function is called that php.ini can disable.
static PHP_FUNCTION(cairo_plain_time_limit)
{
	ZEND_PARSE_PARAMETERS_NONE();
	zend_long seconds = 0;
	if (cfg_get_long("cairo.max_execution_time", &seconds) == FAILURE || seconds < 0) {
		seconds = 0;
	}
	RETURN_LONG(seconds);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_plain_call, 0, 0, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry functions[] = {
	PHP_FE(cairo_plain_call, arginfo_cairo_plain_call)
	PHP_FE(cairo_plain_time_limit, arginfo_cairo_plain_call)
	PHP_FE_END
};

static const cairo_cserver server = {
	.begin = begin,
	.serve = serve,
	.closed = closed,
	.end = end,
	.read_cookies = read_cookies,
	.register_variables = server_vars,
	.read_post = read_post,
	.write = cairo_plain_write,
	.flush = cairo_plain_flush,
	.send_headers = cairo_plain_send_headers,
};

const cairo_extension cairo_plain_request = {
	.startup = cairo_plain_answer_startup,
	.request_shutdown = request_shutdown,
	.functions = functions,
	.cserver = &server,
};
