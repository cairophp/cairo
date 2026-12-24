// refused: MAKES_LIBC_was_not_said_of_getenv
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(void) { OWN_LIBC(char, home); libc_new(home, getenv, "HOME"); }
