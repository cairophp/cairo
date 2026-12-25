// refused: no member named
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(void) { OWN_LIBC(char, m); mem_new(m, 8); }
