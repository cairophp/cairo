// refused: own.h: this index is past the end of the memory
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

long f(void) { OWN_MEM(long, m); mem_new(m, 4); return mem_at(m, 4); }
