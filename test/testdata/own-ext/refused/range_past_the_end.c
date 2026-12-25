// refused: own.h: this index is past the end of the memory
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(const long *from) { OWN_MEM(long, m); mem_new(m, 4); mem_write(m, 2, from, 3); }
