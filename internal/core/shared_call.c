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

// The steps of an atomic, in the low four bits of what cairo_atomic() is
// asked, and what the atomic holds, in the bits above. Keep in sync with
// shared_atomic.go and Cairo\Sync\Atomic.
enum { ATOMIC_LOAD, ATOMIC_STORE, ATOMIC_ADD, ATOMIC_SWAP, ATOMIC_COMPARE_AND_SWAP };
enum { ATOMIC_INT, ATOMIC_FLOAT, ATOMIC_BOOL, ATOMIC_KINDS };

static int64_t bits_of_float(double value)
{
	union { double value; int64_t bits; } as = {.value = value};
	return as.bits;
}

static double float_of_bits(int64_t bits)
{
	union { int64_t bits; double value; } as = {.bits = bits};
	return as.value;
}

// The bits that Go keeps for value in an atomic that holds kind: an int as
// it is, a float's own bits (an int is a float there, as for a float
// parameter), 1 or 0 for a bool. False with a TypeError for another type.
static bool atomic_bits(zval *value, int kind, int64_t *bits)
{
	static const char *const holds[ATOMIC_KINDS] = {"an int", "a float", "a bool"};
	ZVAL_DEREF(value);
	zend_uchar type = Z_TYPE_P(value);
	if (kind == ATOMIC_INT && type == IS_LONG) {
		*bits = Z_LVAL_P(value);
	} else if (kind == ATOMIC_FLOAT && type == IS_DOUBLE) {
		*bits = bits_of_float(Z_DVAL_P(value));
	} else if (kind == ATOMIC_FLOAT && type == IS_LONG) {
		*bits = bits_of_float((double)Z_LVAL_P(value));
	} else if (kind == ATOMIC_BOOL && (type == IS_TRUE || type == IS_FALSE)) {
		*bits = type == IS_TRUE;
	} else {
		zend_type_error("an Atomic that holds %s was given %s", holds[kind], zend_zval_type_name(value));
		return false;
	}
	return true;
}

// cairo_atomic(int $what, int $id, int|float|bool $a = 0, int|float|bool
// $b = 0): int|float|bool|null. One step on the shared atomic $id: the
// value or the one before, as what the atomic holds; whether a
// compare-and-swap was made; null for a store.
PHP_FUNCTION(cairo_atomic)
{
	zend_long what, id;
	zval *a = NULL, *b = NULL;
	ZEND_PARSE_PARAMETERS_START(2, 4)
		Z_PARAM_LONG(what)
		Z_PARAM_LONG(id)
		Z_PARAM_OPTIONAL
		Z_PARAM_ZVAL(a)
		Z_PARAM_ZVAL(b)
	ZEND_PARSE_PARAMETERS_END();
	if (what < 0 || (what >> 4) >= ATOMIC_KINDS || id < 0 || id > INT_MAX) {
		zend_throw_error(NULL, "cairo_atomic(): no such atomic, or no such step");
		RETURN_THROWS();
	}
	int step = (int)what & 15, kind = (int)(what >> 4);
	if (step == ATOMIC_ADD && kind == ATOMIC_BOOL) {
		zend_throw_exception(spl_ce_LogicException, "add() is for an Atomic that holds a number, and this one holds a bool", 0);
		RETURN_THROWS();
	}
	int64_t x = 0, y = 0, out = 0;
	if ((a != NULL && !atomic_bits(a, kind, &x)) || (b != NULL && !atomic_bits(b, kind, &y))) {
		RETURN_THROWS();
	}
	if (!goAtomic((int)what, (int)id, x, y, &out)) {
		zend_throw_error(NULL, "cairo_atomic(): no such atomic, or no such step");
		RETURN_THROWS();
	}
	if (step == ATOMIC_STORE) {
		RETURN_NULL();
	}
	if (step == ATOMIC_COMPARE_AND_SWAP || kind == ATOMIC_BOOL) {
		RETURN_BOOL(out != 0);
	}
	if (kind == ATOMIC_FLOAT) {
		RETURN_DOUBLE(float_of_bits(out));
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
	int n = 0, status = MAP_UNKNOWN, ok = SUCCESS;
	{
		OWN_LIBC(char, res);
		libc_new(res, goShared, (int)what, (int)id, text_piece_int(&sent, 0, kn), text_piece_int(&sent, kn, an),
			text_piece_int(&sent, at_b, bn), small, (int)sizeof(small), &n, &status);
		text_drop(&sent);
		size_t len = n < 0 ? 0 : (size_t)n;
		if (status == MAP_DONE) {
			ok = libc_of(res) == NULL ? cairo_wire_decode(small, len, return_value)
				: cairo_wire_decode_held(libc_of(res), len, return_value);
		}
	}
	if (ok == CAIRO_WIRE_FATAL) {
		zend_bailout();
	}
	if (status != MAP_DONE) {
		refused(status);
		RETURN_THROWS();
	}
	if (ok == FAILURE) {
		zend_throw_exception(NULL, "cairo: malformed answer from Go", 0);
		RETURN_THROWS();
	}
}

// cairo_kept(string $text): string. The text for something that the thread
// keeps, the name of a shared thing: a literal of a script that opcache does
// not have goes with the script (code_tables.c), whoever still has it, because
// PHP counts no reference to a literal.
PHP_FUNCTION(cairo_kept)
{
	zend_string *text;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(text)
	ZEND_PARSE_PARAMETERS_END();
	if (ZSTR_IS_INTERNED(text) && (GC_FLAGS(text) & IS_STR_PERMANENT) == 0) {
		OWN_STR(copy);
		str_set(&copy, ZSTR_VAL(text), ZSTR_LEN(text));
		val_set_str(return_value, &copy);
		return;
	}
	val_set_str_shared(return_value, text);
}
