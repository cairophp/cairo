// refused: no ZEND_HASH_FOREACH_VAL() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

zend_long f(HashTable *array)
{
	zend_long strings = 0;
	zval *item;
	ZEND_HASH_FOREACH_VAL(array, item) {
		strings += Z_TYPE_P(item) == IS_STRING;
	} ZEND_HASH_FOREACH_END();
	return strings;
}
