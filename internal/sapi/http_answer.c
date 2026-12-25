// The answer to an HTTP request, on its way from PHP to Go.

#include <limits.h>

#include <php.h>
#include <zend_smart_str.h>

#include "extension.h"
#include "http_answer.h"
#include "wire.h"
#include "_cgo_export.h"
#include "own.h"

static void put_u32(smart_str *out, uint32_t v)
{
	char b[4] = {(char)(v & 0xff), (char)(v >> 8 & 0xff), (char)(v >> 16 & 0xff), (char)(v >> 24 & 0xff)};
	smart_str_appendl(out, b, 4);
}

static void put_string(smart_str *out, const char *s, size_t len)
{
	smart_str_appendc(out, TAG_STRING);
	put_u32(out, (uint32_t)len);
	smart_str_appendl(out, s, len);
}

// One value as a string: its own, or the one made of it, which for an object
// is code of the app (__toString()). FAILURE: it has none, and an exception
// is pending.
static int put_value(smart_str *out, zval *value)
{
	OWN_STR(s);
	str_new(&s, zval_try_get_string, value);
	if (str_of(&s) == NULL) {
		return FAILURE;
	}
	put_string(out, ZSTR_VAL(str_of(&s)), ZSTR_LEN(str_of(&s)));
	return SUCCESS;
}

// One header's values. The list is held while it is walked (EACH_VAL): the
// code that makes a value a string can reach the list through a reference,
// and what it writes there then goes to a copy of its own. The answer has
// the values that the list had when the walk began.
static int put_list(smart_str *out, HashTable *list)
{
	zval *item;
	smart_str_appendc(out, TAG_LIST);
	put_u32(out, zend_hash_num_elements(list));
	EACH_VAL(list, item) {
		if (put_value(out, item) == FAILURE) {
			return FAILURE;
		}
	}
	return SUCCESS;
}

int cairo_encode_http_answer(zend_long status, HashTable *headers, smart_str *out)
{
	uint64_t u = (uint64_t)(int64_t)status;
	smart_str_appendc(out, TAG_INT);
	for (int i = 0; i < 8; i++) {
		smart_str_appendc(out, (char)(u >> (8 * i) & 0xff));
	}
	smart_str_appendc(out, TAG_MAP);
	put_u32(out, zend_hash_num_elements(headers));
	zend_string *key;
	zend_ulong idx;
	zval *val;
	EACH_KEY_VAL(headers, idx, key, val) {
		if (key != NULL) {
			put_u32(out, (uint32_t)ZSTR_LEN(key));
			smart_str_appendl(out, ZSTR_VAL(key), ZSTR_LEN(key));
		} else {
			// The name is the number as PHP shows the key, with its sign.
			char num[MAX_LENGTH_OF_LONG + 1];
			int n = snprintf(num, sizeof(num), ZEND_LONG_FMT, (zend_long)idx);
			put_u32(out, (uint32_t)n);
			smart_str_appendl(out, num, (size_t)n);
		}
		ZVAL_DEREF(val);
		if (Z_TYPE_P(val) != IS_ARRAY) {
			// A single value: header('X: y') style.
			smart_str_appendc(out, TAG_LIST);
			put_u32(out, 1);
			if (put_value(out, val) == FAILURE) {
				return FAILURE;
			}
			continue;
		}
		if (put_list(out, Z_ARRVAL_P(val)) == FAILURE) {
			return FAILURE;
		}
	}
	return SUCCESS;
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_respond_http, 0, 0, 4)
	ZEND_ARG_INFO(0, id)
	ZEND_ARG_INFO(0, status)
	ZEND_ARG_INFO(0, headers)
	ZEND_ARG_INFO(0, body)
ZEND_END_ARG_INFO()

// cairo_respond_http(int $id, int $status, array $headers, string $body):
// void answers an HTTP request. The status and headers go to Go as
// cairo_encode_http_answer() writes them (no JSON on either side), the body as raw bytes.
static PHP_FUNCTION(cairo_respond_http)
{
	zend_long id, status;
	HashTable *headers;
	char *body;
	size_t blen;
	ZEND_PARSE_PARAMETERS_START(4, 4)
		Z_PARAM_LONG(id)
		Z_PARAM_LONG(status)
		Z_PARAM_ARRAY_HT(headers)
		Z_PARAM_STRING(body, blen)
	ZEND_PARSE_PARAMETERS_END();
	if (blen > INT_MAX) {
		zend_value_error("cairo_respond_http(): the body is larger than 2 GB");
		RETURN_THROWS();
	}
	OWN_TEXT(meta);
	if (cairo_encode_http_answer(status, headers, text_of(&meta)) == FAILURE || text_len(&meta) > INT_MAX) {
		if (EG(exception) == NULL) {
			zend_value_error("cairo_respond_http(): the headers are larger than 2 GB");
		}
		RETURN_THROWS();
	}
	int queued = cairo_answer(id, text_span(&meta), body, blen);
	if (queued != 0) {
		zend_throw_error(NULL, "cairo_respond_http(): no memory for the answer");
		RETURN_THROWS();
	}
}

static const zend_function_entry cairo_http_answer_functions[] = {
	PHP_FE(cairo_respond_http, arginfo_cairo_respond_http)
	PHP_FE_END
};

const cairo_extension cairo_http_answer = {.functions = cairo_http_answer_functions};
