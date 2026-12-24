// proved: the loop that was measured slow: numbers are pushed, then summed by
// an index that counts up to the list's count.
#define OWN_PROVES_INDEX
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

zend_long f(zend_long n)
{
	LIST(zend_long) numbers = {0};
	for (zend_long i = 0; i < n; i++) {
		list_push(&numbers, i);
	}
	zend_long total = 0;
	for (uint32_t i = 0; i < list_count(&numbers); i++) {
		total += list_at(&numbers, i);
	}
	list_drop(&numbers);
	return total;
}
