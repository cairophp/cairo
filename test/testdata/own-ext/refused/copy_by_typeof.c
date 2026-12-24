// refused: poisoned
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(void) { OWN_VAL(a); __typeof__(a) b = a; (void)b; }
