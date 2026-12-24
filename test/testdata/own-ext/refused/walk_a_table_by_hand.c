// refused: no ZEND_HASH_MAP_FOREACH_PTR() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

zend_long f(HashTable *table)
{
	zend_long found = 0;
	int *n;
	ZEND_HASH_MAP_FOREACH_PTR(table, n) {
		found += *n;
	} ZEND_HASH_FOREACH_END();
	return found;
}
