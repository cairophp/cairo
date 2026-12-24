// found: use-after-free
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

// The address of an element, kept while its list grows.
long f(void)
{
	LIST(long) numbers = {0};
	list_push(&numbers, 1);
	long *first = &list_at(&numbers, 0);
	list_reserve(&numbers, 64);
	long value = *first;
	list_drop(&numbers);
	return value;
}
