// refused: incompatible pointer type
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

LIBC_SLOT(struct node, node_slot);
struct node { int number; node_slot next; char room[64]; };
struct small { int number; };
void f(node_slot *slot) { OWN_LIBC_ONE(struct small, made); if (libc_one(made)) { libc_keep(*slot, made); } }
