// refused: void value not ignored | incompatible result type
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

struct node { int number; };
struct node *made(void);
MAKES_LIBC_ONE(made);
struct node *f(void) { OWN_LIBC_ONE(struct node, m); return libc_one_new(m, made); }
