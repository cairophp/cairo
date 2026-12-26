// refused: poisoned
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

char *f(void) { OWN_LIBC_MEM(char, m); return libc_mem_new(m, 4) ? m.own_cm_ : NULL; }
