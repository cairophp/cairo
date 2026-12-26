// refused: no pecalloc() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void *f(void) { return pecalloc(2, 8, 1); }
