// refused: read-only | const-qualified
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(void) { OWN_STR(a); OWN_STR(b); b = a; }
