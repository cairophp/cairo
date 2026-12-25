// The scripts of cairo serve on a folder or a plain script (php/plain.php)
// as PHP's own SAPI requests, the way PHP-FPM serves them: the thread takes
// the call in C (cserve.h in internal/core), PHP's startup fills $_GET,
// $_POST, $_COOKIE and $_FILES from SG(request_info) and these callbacks,
// $_SERVER is registered here, and what the script writes and the headers
// it sets become the answer (plain_answer.c). No PHP of Cairo's runs around
// the script.

#include <time.h>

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
#include "plain_request.h"
#include "wire.h"

static __thread bool serving;    // a request of this server runs on the thread
static __thread int64_t call;
static __thread zval ev;         // the call's event (internal/wire, decoded)
static __thread HashTable *script;
static __thread const char *cookie;
static __thread size_t posted;   // what read_post gave of the body
// Where Cairo's PHP files are, and whether the server's code was reloaded:
// the thread outlives its PHP requests.
static __thread char runtime_dir[MAXPATHLEN];
static __thread bool reloaded;

static zval *field(HashTable *ht, const char *key)
{
	return ht != NULL ? zend_hash_str_find(ht, key, strlen(key)) : NULL;
}

// The string under key, NUL-terminated, or "" (len 0).
static const char *str(HashTable *ht, const char *key, size_t *len)
{
	zval *v = field(ht, key);
	if (v == NULL || Z_TYPE_P(v) != IS_STRING) {
		*len = 0;
		return "";
	}
	*len = Z_STRLEN_P(v);
	return Z_STRVAL_P(v);
}

// The first value of request header name (Go has it canonical), or NULL.
static const char *header(const char *name)
{
	zval *hs = field(Z_ARRVAL(ev), "headers");
	zval *list = hs != NULL && Z_TYPE_P(hs) == IS_ARRAY ? field(Z_ARRVAL_P(hs), name) : NULL;
	zval *first = list != NULL && Z_TYPE_P(list) == IS_ARRAY ? zend_hash_index_find(Z_ARRVAL_P(list), 0) : NULL;
	return first != NULL && Z_TYPE_P(first) == IS_STRING ? Z_STRVAL_P(first) : NULL;
}

// The request info that PHP's startup reads, as PHP-FPM sets it.
static void request_info(void)
{
	HashTable *e = Z_ARRVAL(ev);
	size_t n;
	SG(request_info).request_method = str(e, "method", &n);
	SG(request_info).query_string = (char *)str(e, "query", &n);
	SG(request_info).request_uri = (char *)str(e, "path", &n);
	SG(request_info).content_type = header("Content-Type");
	str(e, "body", &n);
	SG(request_info).content_length = (zend_long)n;   // what Go read, as nginx gives PHP-FPM
	cookie = header("Cookie");
	php_handle_auth_data(header("Authorization"));
	SG(sapi_headers).http_response_code = 200;   // PHP's startup leaves the last request's
}

// The deadline of the call, a time of Go's clock (Unix seconds), on the
// clock that the hooks and the hard stop read.
static void deadline(void)
{
	zval *at = field(Z_ARRVAL(ev), "deadline");
	if (at == NULL || Z_TYPE_P(at) != IS_DOUBLE) {
		return;
	}
	struct timespec real, mono;
	clock_gettime(CLOCK_REALTIME, &real);
	clock_gettime(CLOCK_MONOTONIC, &mono);
	double left = Z_DVAL_P(at) - ((double)real.tv_sec + (double)real.tv_nsec / 1e9);
	int64_t now = (int64_t)mono.tv_sec * 1000000000 + mono.tv_nsec;
	int64_t tick = now + (left > 0 ? (int64_t)(left * 1e9) : 0);
	cairo_stack_set_deadline(tick > 0 ? tick : 1);
}

static void begin(int64_t id, const char *event, size_t len)
{
	serving = true;
	call = id;
	cairo_plain_answer_begin(id);
	// Before the PHP request starts, where a fatal error has nowhere to
	// return to: an event past memory_limit is refused, not fatal.
	if (cairo_wire_decode_event(event, len, &ev) != SUCCESS || Z_TYPE(ev) != IS_ARRAY) {
		zval_ptr_dtor(&ev);
		ZVAL_UNDEF(&ev);
		return;
	}
	zval *sc = field(Z_ARRVAL(ev), "script");
	script = sc != NULL && Z_TYPE_P(sc) == IS_ARRAY ? Z_ARRVAL_P(sc) : NULL;
	if (script == NULL) {
		zval_ptr_dtor(&ev);
		ZVAL_UNDEF(&ev);
		return;
	}
	request_info();
	deadline();
}

static void put(zval *arr, const char *key, const char *val, size_t len)
{
	php_register_variable_safe(key, val, len, arr);
}

// REMOTE_ADDR and REMOTE_PORT from Go's host:port ([v6]:port).
static void put_remote(zval *arr)
{
	size_t n;
	const char *remote = str(Z_ARRVAL(ev), "remote", &n);
	const char *colon = zend_memrchr(remote, ':', n);
	if (colon == NULL) {
		put(arr, "REMOTE_ADDR", remote, n);
		put(arr, "REMOTE_PORT", "", 0);
		return;
	}
	size_t hl = (size_t)(colon - remote);
	if (hl >= 2 && remote[0] == '[' && remote[hl - 1] == ']') {
		put(arr, "REMOTE_ADDR", remote + 1, hl - 2);
	} else {
		put(arr, "REMOTE_ADDR", remote, hl);
	}
	put(arr, "REMOTE_PORT", colon + 1, n - hl - 1);
}

// One request header as CGI names it: HTTP_X_Y, or CONTENT_TYPE and
// CONTENT_LENGTH as they are, with its values joined by ", ".
static void put_header(zval *arr, zend_string *name, HashTable *values)
{
	char key[256];
	bool plain = zend_string_equals_literal_ci(name, "Content-Type") || zend_string_equals_literal_ci(name, "Content-Length");
	size_t off = plain ? 0 : 5;
	if (ZSTR_LEN(name) + off >= sizeof(key)) {
		return;   // Go's header limit lets no such name through
	}
	memcpy(key, "HTTP_", off);
	for (size_t i = 0; i < ZSTR_LEN(name); i++) {
		char c = ZSTR_VAL(name)[i];
		key[off + i] = c == '-' ? '_' : (char)toupper((unsigned char)c);
	}
	key[off + ZSTR_LEN(name)] = '\0';
	smart_str val = {0};
	zval *item;
	ZEND_HASH_FOREACH_VAL(values, item) {
		if (Z_TYPE_P(item) == IS_STRING) {
			if (val.s != NULL) {
				smart_str_appendl(&val, ", ", 2);
			}
			smart_str_appendl(&val, Z_STRVAL_P(item), Z_STRLEN_P(item));
		}
	} ZEND_HASH_FOREACH_END();
	put(arr, key, val.s ? ZSTR_VAL(val.s) : "", val.s ? ZSTR_LEN(val.s) : 0);
	smart_str_free(&val);
}

static void put_headers(zval *arr)
{
	zval *hs = field(Z_ARRVAL(ev), "headers");
	if (hs == NULL || Z_TYPE_P(hs) != IS_ARRAY) {
		return;
	}
	zend_ulong idx;
	zend_string *name;
	zval *values;
	ZEND_HASH_FOREACH_KEY_VAL(Z_ARRVAL_P(hs), idx, name, values) {
		if (Z_TYPE_P(values) != IS_ARRAY) {
			continue;
		}
		if (name != NULL) {
			put_header(arr, name, Z_ARRVAL_P(values));
			continue;
		}
		// PHP keeps a name that is a whole number as an integer key: the
		// header is named by the number, with its sign.
		zend_string *number = zend_long_to_str((zend_long)idx);
		put_header(arr, number, Z_ARRVAL_P(values));
		zend_string_release(number);
	} ZEND_HASH_FOREACH_END();
}

// key is a, then sep and b when there is a b.
static void put_joined(zval *arr, const char *key, const char *a, size_t an, const char *sep, const char *b, size_t bn)
{
	smart_str s = {0};
	smart_str_appendl(&s, a, an);
	if (bn > 0) {
		smart_str_appends(&s, sep);
		smart_str_appendl(&s, b, bn);
	}
	smart_str_0(&s);
	put(arr, key, s.s ? ZSTR_VAL(s.s) : "", s.s ? ZSTR_LEN(s.s) : 0);
	smart_str_free(&s);
}

// $_SERVER with the keys a classic script had before (Superglobals::build()
// and Scripts::runScript()), in their order; PHP adds REQUEST_TIME and
// REQUEST_TIME_FLOAT, and PHP_AUTH_USER and PHP_AUTH_PW as PHP-FPM does.
static void server_vars(zval *arr)
{
	if (Z_TYPE(ev) != IS_ARRAY) {
		return;   // begin() refused the event
	}
	HashTable *e = Z_ARRVAL(ev);
	size_t n, pn, qn, nn, pin;
	const char *path = str(e, "path", &pn), *query = str(e, "query", &qn);
	const char *name = str(script, "name", &nn), *info = str(script, "path_info", &pin);
	const char *v = str(e, "method", &n);
	put(arr, "REQUEST_METHOD", v, n);
	// As the client wrote it, which Go sends when it is not the decoded
	// path: a script prints REQUEST_URI, and decodes it once itself.
	size_t rn;
	const char *raw = str(e, "raw_path", &rn);
	put_joined(arr, "REQUEST_URI", rn > 0 ? raw : path, rn > 0 ? rn : pn, "?", query, qn);
	put(arr, "SCRIPT_NAME", name, nn);
	if (pin > 0) {
		put(arr, "PATH_INFO", info, pin);
	}
	put(arr, "QUERY_STRING", query, qn);
	v = str(e, "proto", &n);
	put(arr, "SERVER_PROTOCOL", v, n);
	zval *tls = field(e, "tls");
	bool https = tls != NULL && Z_TYPE_P(tls) == IS_TRUE;
	if (https) {
		put(arr, "HTTPS", "on", 2);   // nginx sends none for a plain request, and PHP-FPM has none
	}
	put_remote(arr);
	v = str(e, "host", &n);
	const char *colon = memchr(v, ':', n);
	put(arr, "SERVER_NAME", v, colon != NULL ? (size_t)(colon - v) : n);
	if (n > 0) {
		put(arr, "HTTP_HOST", v, n);   // Go keeps the Host header apart from the others
	}
	put_headers(arr);
	v = str(script, "file", &n);
	put(arr, "SCRIPT_FILENAME", v, n);
	put_joined(arr, "PHP_SELF", name, nn, "", info, pin);
	v = str(script, "root", &n);
	put(arr, "DOCUMENT_ROOT", v, n);
	v = str(script, "port", &n);
	put(arr, "SERVER_PORT", v, n);
	put(arr, "SERVER_SOFTWARE", "Cairo", 5);
	put(arr, "GATEWAY_INTERFACE", "CGI/1.1", 7);
	put(arr, "REQUEST_SCHEME", https ? "https" : "http", https ? 5 : 4);
}

static char *read_cookies(void)
{
	return (char *)cookie;
}

static size_t read_post(char *buf, size_t len)
{
	size_t n;
	const char *body = Z_TYPE(ev) == IS_ARRAY ? str(Z_ARRVAL(ev), "body", &n) : "";
	if (Z_TYPE(ev) != IS_ARRAY || posted >= n) {
		return 0;
	}
	size_t take = n - posted < len ? n - posted : len;
	memcpy(buf, body + posted, take);
	posted += take;
	return take;
}

// Runs Cairo's file name of the runtime's directory, as require does.
static void run_runtime_file(const char *name)
{
	char path[MAXPATHLEN];
	if (snprintf(path, sizeof(path), "%s/%s", runtime_dir, name) >= (int)sizeof(path)) {
		return;
	}
	zend_file_handle fh;
	zend_stream_init_filename(&fh, path);
	zend_op_array *op = zend_compile_file(&fh, ZEND_REQUIRE);
	zend_destroy_file_handle(&fh);
	if (op == NULL) {
		return;
	}
	zval rv;
	ZVAL_UNDEF(&rv);
	zend_execute(op, &rv);
	zval_ptr_dtor(&rv);
	destroy_op_array(op);
	efree(op);
}

// The code changed since the server started (Engine.Reload): as runtime.php
// has it for a thread of the runtime, opcache compares its files with the
// disk, or before PHP 8.4 the thread compiles for itself.
static void see_new_code(void)
{
#if PHP_VERSION_ID >= 80400
	static const char *const ini[][2] = {{"opcache.validate_timestamps", "1"}, {"opcache.revalidate_freq", "0"}};
#else
	static const char *const ini[][2] = {{"opcache.enable", "0"}};
#endif
	for (size_t i = 0; i < sizeof(ini) / sizeof(ini[0]); i++) {
		zend_string *name = zend_string_init(ini[i][0], strlen(ini[i][0]), 0);
		zend_alter_ini_entry_chars(name, ini[i][1], strlen(ini[i][1]), PHP_INI_USER, PHP_INI_STAGE_RUNTIME);
		zend_string_release(name);
	}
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
	if (Z_TYPE(ev) != IS_ARRAY) {
		cairo_plain_answer_text(500, "Internal Server Error\n");
		return;
	}
	size_t n;
	const char *file = str(script, "file", &n);
	// As Cairo's classic answer has it: no header that PHP added at start
	// (X-Powered-By), and the script's output in a buffer, so that header()
	// works after echo.
	sapi_header_op(SAPI_HEADER_DELETE_ALL, NULL);
	php_output_start_default();
	char dir[MAXPATHLEN];
	if (n < sizeof(dir)) {
		memcpy(dir, file, n + 1);
		dir[zend_dirname(dir, n)] = '\0';
		VCWD_CHDIR(dir);   // relative includes start where the script is
	}
	cairo_cgi_env_from(server_vars);   // getenv() and $_ENV have them, as under PHP-FPM
	if (reloaded) {
		see_new_code();
	}
	run_runtime_file("plain_request.php");   // Cairo's functions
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
		cairo_plain_answer();
	} zend_end_try();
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
	if (Z_TYPE(ev) != IS_UNDEF) {
		zval_ptr_dtor(&ev);
		ZVAL_UNDEF(&ev);
	}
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
	ZVAL_UNDEF(&ev);
	cairo_plain_answer_end();
	SG(request_info).request_method = NULL;
	SG(request_info).query_string = NULL;
	SG(request_info).request_uri = NULL;
	SG(request_info).content_type = NULL;
	SG(request_info).content_length = 0;
	SG(request_info).cookie_data = NULL;
}

// cairo_plain_runtime(string $dir, bool $reloaded = false): void
// Where the scripts that the thread serves in C find Cairo's PHP files, and
// whether the server's code was reloaded before the thread started.
static PHP_FUNCTION(cairo_plain_runtime)
{
	char *dir;
	size_t len;
	bool again = false;
	ZEND_PARSE_PARAMETERS_START(1, 2)
		Z_PARAM_PATH(dir, len)
		Z_PARAM_OPTIONAL
		Z_PARAM_BOOL(again)
	ZEND_PARSE_PARAMETERS_END();
	if (len >= sizeof(runtime_dir)) {
		zend_value_error("cairo_plain_runtime(): the path is too long");
		RETURN_THROWS();
	}
	memcpy(runtime_dir, dir, len + 1);
	reloaded = again;
}

// cairo_plain_call(): array{id: int, deadline: ?float, values: array}
// The call that the script served in C answers, for the runtime that it
// loads (php/plain_request.php).
static PHP_FUNCTION(cairo_plain_call)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (!serving || Z_TYPE(ev) != IS_ARRAY) {
		zend_throw_error(NULL, "cairo_plain_call(): no script is served in C");
		RETURN_THROWS();
	}
	array_init(return_value);
	add_assoc_long(return_value, "id", call);
	zval *v = field(Z_ARRVAL(ev), "deadline");
	if (v != NULL && Z_TYPE_P(v) == IS_DOUBLE) {
		add_assoc_double(return_value, "deadline", Z_DVAL_P(v));
	} else {
		add_assoc_null(return_value, "deadline");
	}
	v = field(Z_ARRVAL(ev), "values");
	if (v != NULL && Z_TYPE_P(v) == IS_ARRAY) {
		Z_ADDREF_P(v);
		add_assoc_zval(return_value, "values", v);
	} else {
		zval none;
		array_init(&none);
		add_assoc_zval(return_value, "values", &none);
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

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_plain_runtime, 0, 0, 1)
	ZEND_ARG_INFO(0, dir)
	ZEND_ARG_INFO(0, reloaded)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_plain_call, 0, 0, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry functions[] = {
	PHP_FE(cairo_plain_runtime, arginfo_cairo_plain_runtime)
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
