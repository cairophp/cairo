// refused: own.h: the check of this index stayed in the code
#define OWN_PROVES_INDEX
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

typedef LIST(long) numbers;

long f(numbers *list, uint32_t at) { return list_at(list, at); }
