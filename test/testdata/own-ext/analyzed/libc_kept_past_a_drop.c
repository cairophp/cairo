// found: use-after-free
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

// An element of libc's that a slot owns, borrowed into a variable and read
// after the slot let go of it.
LIBC_SLOT(struct node, node_slot);
struct node { int number; node_slot next; };

int f(node_slot *slot)
{
	OWN_LIBC_ONE(struct node, made);
	if (!libc_one(made)) {
		return 0;
	}
	libc_keep(*slot, made);
	const struct node *kept = libc_in(*slot);
	libc_drop(*slot);
	return kept->number;
}
