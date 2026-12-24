// refused: read-only
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

char *made(void);
MAKES_LIBC(made);
void f(void) { OWN_LIBC(char, m); libc_new(m, made); libc_of(m)[0] = 1; }
