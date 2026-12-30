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

// The values of a header in one, as a client that sends one field for each
// means them: joined by ", ", a cookie's by "; ". One value, which is what
// nearly every header has, is the event's own string.
static void put_values(zval *arr, const char *key, size_t key_len, HashTable *values, const char *sep)
{
	zval *only = zend_hash_num_elements(values) == 1 ? zend_hash_index_find(values, 0) : NULL;
	if (only != NULL && Z_TYPE_P(only) == IS_STRING) {
		arr_put_shared_key(arr, key, key_len, only);
		return;
	}
	OWN_TEXT(joined);
	bool more = false;
	zval *item;
	EACH_VAL(values, item) {
		if (Z_TYPE_P(item) == IS_STRING) {
			if (more) {
				smart_str_appendl(text_of(&joined), sep, 2);
			}
			smart_str_appendl(text_of(&joined), Z_STRVAL_P(item), Z_STRLEN_P(item));
			more = true;
		}
	}
	OWN_STR(value);
	str_new(&value, smart_str_extract, text_of(&joined));
	arr_put_str_key(arr, key, key_len, &value);
}

// One request header as CGI names it: HTTP_X_Y, or CONTENT_TYPE and
// CONTENT_LENGTH as they are.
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
	put_values(arr, key, off + ZSTR_LEN(name), values, zend_string_equals_literal_ci(name, "Cookie") ? "; " : ", ");
}

static void put_headers(zval *arr, HashTable *event)
{
	zval *headers = cairo_event_field(event, "headers");
	if (headers == NULL || Z_TYPE_P(headers) != IS_ARRAY) {
		return;
	}
	zend_ulong idx;
	zend_string *name;
	zval *values;
	EACH_KEY_VAL(Z_ARRVAL_P(headers), idx, name, values) {
		if (Z_TYPE_P(values) != IS_ARRAY) {
			continue;
		}
		if (name != NULL) {
			put_header(arr, name, Z_ARRVAL_P(values));
			continue;
		}
		// PHP keeps a name that is a whole number as an integer key: the
		// header is named by the number, with its sign.
		OWN_STR(number);
		str_new(&number, zend_long_to_str, (zend_long)idx);
		put_header(arr, str_of(&number), Z_ARRVAL_P(values));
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

static const zend_function_entry cairo_server_vars_functions[] = {
	PHP_FE(cairo_server_vars, arginfo_cairo_server_vars)
	PHP_FE_END
};

const cairo_extension cairo_server_vars_extension = {.functions = cairo_server_vars_functions};
