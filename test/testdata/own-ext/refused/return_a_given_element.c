// refused: void value not ignored | incompatible result type
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

struct node { int number; };
void *f(void **place) { OWN_LIBC_ONE(struct node, m); return libc_give(*place, m); }
