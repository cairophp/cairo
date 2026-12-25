// proved: memory that is asked with a size and then written and read by a
// signed index that counts up to that size, as most loops in C are written.
#define OWN_PROVES_INDEX
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

zend_long f(zend_long n)
{
	OWN_MEM(zend_long, numbers);
	mem_new(numbers, n);
	for (zend_long i = 0; i < n; i++) {
		mem_at(numbers, i) = i;
	}
	zend_long total = 0;
	for (zend_long i = 0; i < n; i++) {
		total += mem_at(numbers, i);
	}
	return total;
}

zend_long narrow(int n)
{
	OWN_MEM(zend_long, numbers);
	mem_new(numbers, n);
	zend_long total = 0;
	for (int i = 0; i < n; i++) {
		mem_at(numbers, i) = i;
		total += mem_at(numbers, i);
	}
	return total;
}
