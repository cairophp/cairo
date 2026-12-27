// refused: not a structure or union | no member named
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

char *made(void);
MAKES_LIBC(made);
void f(char **place) { OWN_LIBC(char, m); libc_new(m, made); libc_give(*place, m); }
