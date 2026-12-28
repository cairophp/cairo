#include <limits.h>
#include <stdint.h>

#include <php.h>
#include <zend_exceptions.h>
#include <ext/spl/spl_exceptions.h>

#include "shared_call.h"
#include "wire.h"
#include "_cgo_export.h"
#include "own.h"

// unsafe: goShared returns C memory for its caller to free, an answer
// that did not fit the caller's room, or NULL (shared_step.go).
MAKES_LIBC(goShared);

// How a call of goShared ended. Keep in sync with shared_map.go, whose
// numbers a channel's steps answer with too.
enum { MAP_DONE = 0, MAP_UNKNOWN, MAP_TOO_LARGE, MAP_NO_ROOM };

// cairo_atomic(int $what, int $id, int $a = 0, int $b = 0): int. One step
// on the shared integer $id: what the step answers (the value, the one
// before, 1 or 0 for a compare-and-swap), or 0 for a store.
PHP_FUNCTION(cairo_atomic)
{
	zend_long what, id, a = 0, b = 0;
	ZEND_PARSE_PARAMETERS_START(2, 4)
		Z_PARAM_LONG(what)
		Z_PARAM_LONG(id)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG(a)
		Z_PARAM_LONG(b)
	ZEND_PARSE_PARAMETERS_END();
	int64_t out = 0;
	if (what < 0 || what > INT_MAX || id < 0 || id > INT_MAX || !goAtomic((int)what, (int)id, a, b, &out)) {
		zend_throw_error(NULL, "cairo_atomic(): no such atomic, or no such step");
		RETURN_THROWS();
	}
	RETURN_LONG(out);
}

// A map's key as internal/wire's value: an integer, or a string that is
// none, as PHP has the keys of an array ('5' is 5).
static zend_result put_key(zval *key, smart_str *out)
{
	zval number;
	zend_ulong index;
	ZVAL_DEREF(key);
	if (Z_TYPE_P(key) == IS_STRING && ZEND_HANDLE_NUMERIC_STR(Z_STRVAL_P(key), Z_STRLEN_P(key), index)) {
		ZVAL_LONG(&number, (zend_long)index);
		key = &number;
	} else if (Z_TYPE_P(key) != IS_LONG && Z_TYPE_P(key) != IS_STRING) {
		zend_argument_type_error(3, "must be of type string|int, %s given", zend_zval_type_name(key));
		return FAILURE;
	}
	return cairo_wire_encode_value(key, out);
}

static void refused(int status)
{
	switch (status) {
	case MAP_TOO_LARGE:
		zend_throw_exception(spl_ce_LengthException,
			"the value with its key is larger than a shared value may be (App::sharedLimits(), 1 MiB unless set)", 0);
		return;
	case MAP_NO_ROOM:
		zend_throw_exception(spl_ce_OverflowException,
			"the server's shared values are at their limit (App::sharedLimits(), 64 MiB unless set): delete what a map no longer needs", 0);
		return;
	default:
		zend_throw_error(NULL, "cairo_shared(): no such map or channel, or no such step");
	}
}

// cairo_shared(int $what, int $id, int|string|null $key = null, mixed
// $a = null, mixed $b = null): mixed. One step on the shared map $id, or
// on the shared channel $id for a step of a channel's, which takes its value
// as $a: what Go answers for it (shared_map.go, shared_channel.go), decoded.
PHP_FUNCTION(cairo_shared)
{
	zend_long what, id;
	zval *key = NULL, *a = NULL, *b = NULL;
	ZEND_PARSE_PARAMETERS_START(2, 5)
		Z_PARAM_LONG(what)
		Z_PARAM_LONG(id)
		Z_PARAM_OPTIONAL
		Z_PARAM_ZVAL(key)
		Z_PARAM_ZVAL(a)
		Z_PARAM_ZVAL(b)
	ZEND_PARSE_PARAMETERS_END();
	if (what < 0 || what > INT_MAX || id < 0 || id > INT_MAX) {
		refused(MAP_UNKNOWN);
		RETURN_THROWS();
	}
	// The key and the two values, one behind the other.
	OWN_TEXT(sent);
	if (key != NULL && Z_TYPE_P(key) != IS_NULL && put_key(key, text_of(&sent)) == FAILURE) {
		RETURN_THROWS();
	}
	size_t kn = text_len(&sent);
	if (a != NULL && cairo_wire_encode_value(a, text_of(&sent)) == FAILURE) {
		RETURN_THROWS();
	}
	size_t an = text_len(&sent) - kn;
	if (b != NULL && cairo_wire_encode_value(b, text_of(&sent)) == FAILURE) {
		RETURN_THROWS();
	}
	size_t bn = text_len(&sent) - kn - an;
	size_t at_b = kn + an;
	// An answer that fits is written here, and a longer one comes in
	// memory of its own (goShared).
	char small[512];
	int n = 0, status = MAP_UNKNOWN;
	OWN_LIBC(char, res);
	libc_new(res, goShared, (int)what, (int)id, text_piece_int(&sent, 0, kn), text_piece_int(&sent, kn, an),
		text_piece_int(&sent, at_b, bn), small, (int)sizeof(small), &n, &status);
	text_drop(&sent);
	if (status != MAP_DONE) {
		refused(status);
		RETURN_THROWS();
	}
	if (cairo_wire_decode(libc_of(res) != NULL ? libc_of(res) : small, n < 0 ? 0 : (size_t)n, return_value) == FAILURE) {
		zend_throw_exception(NULL, "cairo: malformed answer from Go", 0);
		RETURN_THROWS();
	}
}
