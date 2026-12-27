// refused: MAKES_LIBC_was_not_said_of_made
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

char *made(void);
MAKES_LIBC_ONE(made);
void f(void) { OWN_LIBC(char, m); libc_new(m, made); }
