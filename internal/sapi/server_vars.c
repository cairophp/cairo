// $_SERVER from a request's event, in C: Cairo builds it for every request
// whose code can read it, and in PHP it measured 5.5 us with a browser's
// headers.

#include <ctype.h>
#include <string.h>
#include <sys/time.h>
#include <time.h>

#include <php.h>
#include <zend_smart_str.h>

#include "extension.h"
#include "server_vars.h"
#include "wire.h"
#include "own.h"

zval *cairo_event_field(HashTable *ht, const char *key)
{
	return ht != NULL ? zend_hash_str_find(ht, key, strlen(key)) : NULL;
}

const char *cairo_event_str(HashTable *ht, const char *key, size_t *len)
{
	zval *v = cairo_event_field(ht, key);
	if (v == NULL || Z_TYPE_P(v) != IS_STRING) {
		*len = 0;
		return "";
	}
	*len = Z_STRLEN_P(v);
	return Z_STRVAL_P(v);
}

void cairo_server_var(zval *arr, const char *key, const char *val, size_t len)
{
	OWN_STR(value);
	str_new(&value, zend_string_init, val, len, 0);
	arr_put_str_key(arr, key, strlen(key), &value);
}

void cairo_server_var_joined(zval *arr, const char *key, const char *a, size_t an, const char *sep, const char *b, size_t bn)
{
	if (bn == 0) {
		cairo_server_var(arr, key, a, an);
		return;
	}
	OWN_STR(value);
	str_new(&value, zend_string_concat3, a, an, sep, strlen(sep), b, bn);
	arr_put_str_key(arr, key, strlen(key), &value);
}

void cairo_server_vars_line(zval *arr, HashTable *event, const char *script_name, size_t name_len, const char *path_info, size_t info_len)
{
	size_t n, pn, rn, qn;
	const char *v = cairo_event_str(event, "method", &n);
	cairo_server_var(arr, "REQUEST_METHOD", v, n);
	// As the client wrote it, which Go sends when it is not the decoded
	// path: an app prints REQUEST_URI, and decodes it once itself.
	const char *path = cairo_event_str(event, "path", &pn), *raw = cairo_event_str(event, "raw_path", &rn);
	const char *query = cairo_event_str(event, "query", &qn);
	cairo_server_var_joined(arr, "REQUEST_URI", rn > 0 ? raw : path, rn > 0 ? rn : pn, "?", query, qn);
	cairo_server_var(arr, "SCRIPT_NAME", script_name, name_len);
	if (path_info != NULL) {
		cairo_server_var(arr, "PATH_INFO", path_info, info_len);
	}
	cairo_server_var(arr, "QUERY_STRING", query, qn);
	v = cairo_event_str(event, "proto", &n);
	cairo_server_var(arr, "SERVER_PROTOCOL", v, n);
}

bool cairo_server_vars_tls(zval *arr, HashTable *event)
{
	zval *tls = cairo_event_field(event, "tls");
	bool https = tls != NULL && Z_TYPE_P(tls) == IS_TRUE;
	if (https) {
		cairo_server_var(arr, "HTTPS", "on", 2);
	}
	return https;
}

// REMOTE_ADDR and REMOTE_PORT from Go's host:port ([v6]:port).
static void put_remote(zval *arr, HashTable *event)
{
	size_t n;
	const char *remote = cairo_event_str(event, "remote", &n);
	const char *colon = zend_memrchr(remote, ':', n);
	if (colon == NULL) {
		cairo_server_var(arr, "REMOTE_ADDR", remote, n);
		cairo_server_var(arr, "REMOTE_PORT", "", 0);
		return;
	}
	size_t host = (size_t)(colon - remote);
	bool brackets = host >= 2 && remote[0] == '[' && remote[host - 1] == ']';
	cairo_server_var(arr, "REMOTE_ADDR", remote + brackets, host - 2 * brackets);
	cairo_server_var(arr, "REMOTE_PORT", colon + 1, n - host - 1);
}

// How much of a Host header is the host: all before its port. An IPv6
// address is in brackets, which it keeps, and its colons are no port's.
static size_t host_name(const char *host, size_t n)
{
	const char *end = n > 0 && host[0] == '[' ? memchr(host, ']', n) : NULL;
	if (end != NULL) {
		return (size_t)(end - host) + 1;
	}
	const char *colon = memchr(host, ':', n);
	return colon != NULL ? (size_t)(colon - host) : n;
}

// Joins the values of one header: the client sent it more than once, and it
// means them: joined by ", ", a cookie's by "; ".
static void put_joined(zval *arr, const char *key, size_t key_len, cairo_wire_head *head, const char *first, uint32_t n, const char *sep)
{
	OWN_TEXT(joined);
	smart_str_appendl(text_of(&joined), first, n);
	const char *value;
	while (cairo_wire_head_value(head, &value, &n)) {
		smart_str_appendl(text_of(&joined), sep, 2);
		smart_str_appendl(text_of(&joined), value, n);
	}
	OWN_STR(all);
	str_new(&all, smart_str_extract, text_of(&joined));
	arr_put_str_key(arr, key, key_len, &all);
}

static bool named(const char *name, size_t len, const char *is)
{
	return len == strlen(is) && strncasecmp(name, is, len) == 0;
}

// One request header as CGI names it: HTTP_X_Y, or CONTENT_TYPE and
// CONTENT_LENGTH as they are. Nearly every header has one value.
static void put_header(zval *arr, const char *name, size_t len, cairo_wire_head *head)
{
	char key[256];
	size_t off = named(name, len, "Content-Type") || named(name, len, "Content-Length") ? 0 : 5;
	if (len + off >= sizeof(key)) {
		return;   // Go's header limit lets no such name through
	}
	memcpy(key, "HTTP_", off);
	for (size_t i = 0; i < len; i++) {
		key[off + i] = name[i] == '-' ? '_' : (char)toupper((unsigned char)name[i]);
	}
	key[off + len] = '\0';
	const char *value = "";
	uint32_t n = 0;
	cairo_wire_head_value(head, &value, &n);
	if (head->values > 0) {
		put_joined(arr, key, off + len, head, value, n, named(name, len, "Cookie") ? "; " : ", ");
		return;
	}
	OWN_STR(only);
	str_new(&only, zend_string_init_fast, value, n);
	arr_put_str_key(arr, key, off + len, &only);
}

static void put_headers(zval *arr, HashTable *event)
{
	size_t len;
	const char *bytes = cairo_event_str(event, "head", &len), *name;
	cairo_wire_head head = cairo_wire_head_of(bytes, len);
	uint32_t n;
	while (cairo_wire_head_name(&head, &name, &n)) {
		put_header(arr, name, n, &head);
	}
}

void cairo_server_vars_peer(zval *arr, HashTable *event)
{
	put_remote(arr, event);
	size_t n;
	const char *host = cairo_event_str(event, "host", &n);
	cairo_server_var(arr, "SERVER_NAME", host, host_name(host, n));
	if (n > 0) {
		cairo_server_var(arr, "HTTP_HOST", host, n);   // Go keeps the Host header apart from the others
	}
	put_headers(arr, event);
}

static void put_time(zval *arr)
{
	struct timeval now;
	gettimeofday(&now, NULL);
	OWN_VAL(exact);
	ZVAL_DOUBLE(val_of(&exact), (double)now.tv_sec + (double)now.tv_usec / 1000000.0);
	arr_put(arr, "REQUEST_TIME_FLOAT", &exact);
	OWN_VAL(second);
	ZVAL_LONG(val_of(&second), now.tv_sec);
	arr_put(arr, "REQUEST_TIME", &second);
}

// The port the server listens on. A server on a Unix socket has none of its
// own, and gets the one of its protocol.
static void put_port(zval *arr, HashTable *event, bool https)
{
	zval *port = cairo_event_field(event, "port");
	OWN_STR(text);
	if (port != NULL && Z_TYPE_P(port) == IS_LONG) {
		str_new(&text, zend_long_to_str, Z_LVAL_P(port));
	} else {
		str_new(&text, zend_long_to_str, https ? 443 : 80);
	}
	arr_put_str(arr, "SERVER_PORT", &text);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_server_vars, 0, 0, 1)
	ZEND_ARG_TYPE_INFO(0, event, IS_ARRAY, 0)
ZEND_END_ARG_INFO()

// cairo_server_vars(array $event): array
// $_SERVER for a request that no script file answers: the path is its
// PATH_INFO and SCRIPT_NAME is empty.
static PHP_FUNCTION(cairo_server_vars)
{
	HashTable *event;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_ARRAY_HT(event)
	ZEND_PARSE_PARAMETERS_END();
	size_t n;
	const char *path = cairo_event_str(event, "path", &n);
	array_init_size(return_value, 32);
	cairo_server_vars_line(return_value, event, "", 0, path, n);
	put_time(return_value);
	put_port(return_value, event, cairo_server_vars_tls(return_value, event));
	cairo_server_vars_peer(return_value, event);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_head, 0, 0, 1)
	ZEND_ARG_TYPE_INFO(0, head, IS_STRING, 0)
ZEND_END_ARG_INFO()

// cairo_head(string $head): array<int|string, list<string>> unpacks the
// headers of an event.
static PHP_FUNCTION(cairo_head)
{
	zend_string *head;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(head)
	ZEND_PARSE_PARAMETERS_END();
	if (cairo_wire_decode(ZSTR_VAL(head), ZSTR_LEN(head), return_value) != SUCCESS || Z_TYPE_P(return_value) != IS_ARRAY) {
		val_drop(return_value);
		RETURN_EMPTY_ARRAY();
	}
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_head_value, 0, 0, 2)
	ZEND_ARG_TYPE_INFO(0, head, IS_STRING, 0)
	ZEND_ARG_TYPE_INFO(0, name, IS_STRING, 0)
ZEND_END_ARG_INFO()

// cairo_head_value(string $head, string $name): ?string is the first value
// of one header, by its name in any case.
static PHP_FUNCTION(cairo_head_value)
{
	zend_string *bytes, *want;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_STR(bytes)
		Z_PARAM_STR(want)
	ZEND_PARSE_PARAMETERS_END();
	cairo_wire_head head = cairo_wire_head_of(ZSTR_VAL(bytes), ZSTR_LEN(bytes));
	const char *name, *value;
	uint32_t n;
	while (cairo_wire_head_name(&head, &name, &n)) {
		if (n == ZSTR_LEN(want) && strncasecmp(name, ZSTR_VAL(want), n) == 0) {
			if (cairo_wire_head_value(&head, &value, &n)) {
				RETVAL_STRINGL(value, n);
			}
			return;
		}
	}
}

static const zend_function_entry cairo_server_vars_functions[] = {
	PHP_FE(cairo_head, arginfo_cairo_head)
	PHP_FE(cairo_head_value, arginfo_cairo_head_value)
	PHP_FE(cairo_server_vars, arginfo_cairo_server_vars)
	PHP_FE_END
};

const cairo_extension cairo_server_vars_extension = {.functions = cairo_server_vars_functions};
