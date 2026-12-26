// refused: not a structure or union | no member named
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

LIBC_SLOT(struct node, node_slot);
struct node { int number; node_slot next; };
void f(node_slot *slot) { OWN_MEM(struct node, m); mem_new(m, 1); libc_keep(*slot, m); }
