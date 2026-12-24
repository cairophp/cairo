// found: out-of-bounds
#include <php.h>
#include <zend_smart_str.h>
#include "../../../../internal/core/own.h"

// A function that is given memory with its count and writes at the count.
static void fill(long *to, size_t count)
{
	to[count] = 0;
}

void f(void)
{
	OWN_MEM(long, numbers);
	mem_new(numbers, 4);
	fill(mem_span(numbers));
}
