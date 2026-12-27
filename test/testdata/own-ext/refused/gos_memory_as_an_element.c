// refused: MAKES_LIBC_ONE_was_not_said_of_made
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

struct node { int number; };
struct node *made(void);
MAKES_LIBC(made);
void f(void) { OWN_LIBC_ONE(struct node, m); libc_one_new(m, made); }
