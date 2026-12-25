// proved: an index that is wider than a list's count, and one that is
// narrower than the count of memory.
#define OWN_PROVES_INDEX
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

zend_long wider(zend_long n)
{
	LIST(zend_long) numbers = {0};
	for (zend_long i = 0; i < n; i++) {
		list_push(&numbers, i);
	}
	zend_long total = 0;
	for (size_t i = 0; i < list_count(&numbers); i++) {
		total += list_at(&numbers, i);
	}
	list_drop(&numbers);
	return total;
}

zend_long narrower(zend_long n)
{
	OWN_MEM(zend_long, numbers);
	mem_new(numbers, n);
	zend_long total = 0;
	for (uint32_t i = 0; i < mem_count(numbers); i++) {
		mem_at(numbers, i) = 1;
		total += mem_at(numbers, i);
	}
	return total;
}
