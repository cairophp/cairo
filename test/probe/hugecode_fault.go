package probe

// A move of the binary's code onto huge pages that fails after the code is
// gone, for test/huge_code_test.go: the kernel's mremap() can fail there, but
// no test can make it. internal/sapi/hugecode.c asks
// cairo_hugecode_test_fault() before it moves the code, which is before
// Go's runtime starts, so the test says so in the environment.

/*
#include <stdbool.h>
#include <stdlib.h>

bool cairo_hugecode_test_fault(void)
{
	return getenv("CAIRO_TEST_HUGECODE_FAULT") != NULL;
}
*/
import "C"
