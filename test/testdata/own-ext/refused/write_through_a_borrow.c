// refused: read-only
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(void) { OWN_MEM(char, m); mem_new(m, 8); mem_of(m)[0] = 1; }
