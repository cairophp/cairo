// refused: read-only | const-qualified
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

LIBC_SLOT(struct node, node_slot);
struct node { int number; node_slot next; };
void f(node_slot *to, node_slot *from) { *to = *from; }
