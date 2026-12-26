// refused: read-only
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(void) { OWN_LIBC_MEM(char, m); if (libc_mem_new(m, 4)) { libc_mem_of(m)[0] = 1; } }
