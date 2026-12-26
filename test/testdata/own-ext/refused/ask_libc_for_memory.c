// refused: no malloc() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void *f(void) { return malloc(8); }
