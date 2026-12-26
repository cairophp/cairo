// refused: not a structure or union
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(char **field) { libc_drop(*field); }
