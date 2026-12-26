// refused: poisoned
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

LIBC_SLOT(struct node, node_slot);
struct node { int number; node_slot next; };
void f(node_slot *slot, struct node *borrowed) { slot->own_c1_ = borrowed; }
