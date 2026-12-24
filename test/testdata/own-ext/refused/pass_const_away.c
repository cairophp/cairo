// refused: discards
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void fills(char *to);
void f(void) { OWN_MEM(char, m); mem_new(m, 8); fills(mem_of(m)); }
