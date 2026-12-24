// proved: the first and the last element of a list that is known to have one.
#define OWN_PROVES_INDEX
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

typedef LIST(zend_long) numbers;

zend_long f(numbers *list)
{
	return list_count(list) > 0 ? list_at(list, 0) + list_at(list, list_count(list) - 1) : 0;
}
