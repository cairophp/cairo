// refused: no pemalloc() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void *f(void) { return pemalloc(8, 1); }
