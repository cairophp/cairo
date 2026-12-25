// refused: no smart_str_free() here
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(smart_str *s) { smart_str_free(s); }
