// refused: incompatible pointer type
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

struct node { int number; };
struct other { long a, b; };
struct other *made(void);
MAKES_LIBC_ONE(made);
void f(void) { OWN_LIBC_ONE(struct node, m); libc_one_new(m, made); }
