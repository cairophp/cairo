// proved: a list that is somebody else's, read through a pointer, also where
// each element goes to a function that could change the list.
#define OWN_PROVES_INDEX
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

typedef LIST(zend_long) numbers;

zend_long sum(numbers *list)
{
	zend_long total = 0;
	for (uint32_t i = 0; i < list_count(list); i++) {
		total += list_at(list, i);
	}
	return total;
}

void seen(zend_long number);

void each(numbers *list)
{
	for (uint32_t i = 0; i < list_count(list); i++) {
		seen(list_at(list, i));
	}
}
