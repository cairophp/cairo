// proved: memory that is written and then read, by an index that counts up
// to its count.
#define OWN_PROVES_INDEX
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

zend_long f(zend_long n)
{
	OWN_MEM(zend_long, numbers);
	mem_new(numbers, n);
	for (size_t i = 0; i < mem_count(numbers); i++) {
		mem_at(numbers, i) = (zend_long)i;
	}
	zend_long total = 0;
	for (size_t i = 0; i < mem_count(numbers); i++) {
		total += mem_at(numbers, i);
	}
	return total;
}
