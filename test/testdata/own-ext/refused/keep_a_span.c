// refused: comma expression has no effect | warn_unused_result
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

char *kept;
void f(void) { OWN_MEM(char, m); mem_new(m, 8); kept = mem_span(m); }
