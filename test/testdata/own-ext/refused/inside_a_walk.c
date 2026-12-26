// refused: poisoned
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

zend_long f(HashTable *array)
{
	zend_long turns = 0;
	zval *item;
	EACH_VAL(array, item) {
		turns += Z_TYPE_P(item) == IS_STRING;
		own_w_.own_wc_ = 0;
	}
	return turns;
}
