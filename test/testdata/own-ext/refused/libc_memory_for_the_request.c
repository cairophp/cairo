// refused: no member named
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void g(char **out);
FILLS_LIBC(g);
void f(void) { OWN_MEM(char, m); g(libc_out(m, g)); }
