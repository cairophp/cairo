// refused: libc_mem_move() moves memory to a place of the same elements
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

void f(void) { OWN_LIBC_MEM(int, numbers); OWN_LIBC_MEM(long, longer); if (libc_mem_new(numbers, 4)) { libc_mem_move(longer, numbers); } }
