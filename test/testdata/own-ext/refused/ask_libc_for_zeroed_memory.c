// refused: no calloc() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void *f(void) { return calloc(2, 8); }
