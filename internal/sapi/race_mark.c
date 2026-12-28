// A value as a number, for the race detector (race.c): whether what a task
// finds in a property is what it saw there before.

#include <php.h>

#include "race_notes.h"
#include "own.h"

// Two values with different marks are different. Two with one mark are taken
// for the same, which a very large or deep array may not be: the detector
// then says nothing. 0 is a value that nothing is known of.
#define MARK_LEVELS 4         // of arrays in arrays
#define MARK_ELEMENTS 256     // of an array and those in it
#define MARK_BYTES 4096       // a longer string is told by its length and its two ends
#define MARK_END 1024

uint64_t cairo_race_mixed(uint64_t mark, uint64_t more)
{
	mark = (mark ^ more) * UINT64_C(0x9FB21C651E98DF25);
	return mark ^ (mark >> 32);
}

static uint64_t mark_of_string(zend_string *s)
{
	if (ZSTR_LEN(s) <= MARK_BYTES) {
		return zend_string_hash_val(s);
	}
	uint64_t ends = cairo_race_mixed(zend_hash_func(ZSTR_VAL(s), MARK_END), zend_hash_func(ZSTR_VAL(s) + ZSTR_LEN(s) - MARK_END, MARK_END));
	return cairo_race_mixed(ends, ZSTR_LEN(s));
}

static uint64_t mark_of(const zval *v, int levels, uint32_t *left);

static uint64_t mark_of_array(zend_array *array, int levels, uint32_t *left)
{
	uint64_t mark = zend_hash_num_elements(array);
	zend_ulong h;
	zend_string *key;
	zval *item;
	EACH_KEY_VAL(array, h, key, item) {
		if (levels == 0 || *left == 0) {
			break;
		}
		--*left;
		mark = cairo_race_mixed(mark, key != NULL ? zend_string_hash_val(key) : h);
		mark = cairo_race_mixed(mark, mark_of(item, levels - 1, left));
	}
	return mark;
}

static uint64_t mark_of(const zval *v, int levels, uint32_t *left)
{
	ZVAL_DEREF(v);
	uint64_t type = Z_TYPE_P(v), mark = 0;
	switch (Z_TYPE_P(v)) {
		case IS_UNDEF: type = IS_NULL; break;
		case IS_NULL: case IS_FALSE: case IS_TRUE: break;
		case IS_LONG: mark = (uint64_t)Z_LVAL_P(v); break;
		case IS_DOUBLE: {
			union { double value; uint64_t bits; } d = {Z_DVAL_P(v)};
			mark = d.bits;
			// 5 is 5.0 in a property that is a float.
			if (ZEND_DOUBLE_FITS_LONG(d.value) && (double)(zend_long)d.value == d.value) {
				type = IS_LONG;
				mark = (uint64_t)(zend_long)d.value;
			}
			break;
		}
		case IS_STRING: mark = mark_of_string(Z_STR_P(v)); break;
		case IS_ARRAY: mark = mark_of_array(Z_ARRVAL_P(v), levels, left); break;
		case IS_OBJECT: mark = (uint64_t)(uintptr_t)Z_OBJ_P(v); break;
		case IS_RESOURCE: mark = (uint64_t)Z_RES_HANDLE_P(v); break;
		default: return 0;
	}
	mark = cairo_race_mixed(cairo_race_mixed(type, mark), type);
	return mark != 0 ? mark : 1;
}

uint64_t cairo_race_mark(const zval *v)
{
	uint32_t left = MARK_ELEMENTS;
	return mark_of(v, MARK_LEVELS, &left);
}

uint64_t cairo_race_quick_mark(const zval *v)
{
	uint32_t left = 0;
	return Z_TYPE_P(v) == IS_ARRAY ? 0 : mark_of(v, 0, &left);
}

uint64_t cairo_race_assigned_mark(const zend_property_info *info, const zval *v)
{
	ZVAL_DEREF(v);
	if (ZEND_TYPE_IS_SET(info->type) && !ZEND_TYPE_CONTAINS_CODE(info->type, Z_TYPE_P(v))) {
		bool stays = (Z_TYPE_P(v) == IS_OBJECT && ZEND_TYPE_IS_COMPLEX(info->type))
			|| (Z_TYPE_P(v) == IS_LONG && ZEND_TYPE_CONTAINS_CODE(info->type, IS_DOUBLE));
		if (!stays) {
			return 0;
		}
	}
	return cairo_race_mark(v);
}
