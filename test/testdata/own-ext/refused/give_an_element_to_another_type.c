// refused: incompatible pointer type
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

struct node { int number; };
struct other { long a, b; };
void f(struct other **place) { OWN_LIBC_ONE(struct node, m); libc_give(*place, m); }
