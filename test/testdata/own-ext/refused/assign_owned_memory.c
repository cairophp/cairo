// refused: lvalue | not assignable
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(char *raw) { OWN_MEM(char, m); mem_of(m) = raw; }
