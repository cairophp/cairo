package probe

// What no test could choose otherwise about the move of the binary's code
// onto huge pages, for test/huge_code_test.go. internal/sapi/hugecode.c asks
// cairo_hugecode_test_fault() before it moves the code, which is before
// Go's runtime starts, so the test says what it wants in the environment
// (CAIRO_TEST_HUGECODE_FAULT): a move that fails after the code is gone
// (the kernel's mremap() can fail there), or, with "seal", code that the
// kernel lets nobody replace (mseal(), Linux 6.10, as a loader that seals a
// program's mappings leaves it), where the move is refused and the code
// never leaves.

/*
#include <errno.h>
#include <stdbool.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/syscall.h>
#include <unistd.h>

#ifndef SYS_mseal
#define SYS_mseal 462
#endif

// Seals each mapping of the binary's code. Says so when the kernel cannot,
// for the test to skip.
static void seal_code(void)
{
	char exe[4096], line[4352];
	ssize_t n = readlink("/proc/self/exe", exe, sizeof(exe) - 1);
	FILE *maps = n > 0 ? fopen("/proc/self/maps", "re") : NULL;
	if (maps == NULL) {
		return;
	}
	exe[n] = '\0';
	while (fgets(line, sizeof(line), maps) != NULL) {
		unsigned long from, to;
		char perms[5];
		int path = 0;
		if (sscanf(line, "%lx-%lx %4s %*s %*s %*s %n", &from, &to, perms, &path) != 3 || strcmp(perms, "r-xp") != 0) {
			continue;
		}
		line[strcspn(line, "\n")] = '\0';
		if (path > 0 && strcmp(line + path, exe) == 0 && syscall(SYS_mseal, from, to - from, 0) != 0) {
			fprintf(stderr, "cairo test: mseal: %s\n", strerror(errno));
		}
	}
	fclose(maps);
}

bool cairo_hugecode_test_fault(void)
{
	const char *what = getenv("CAIRO_TEST_HUGECODE_FAULT");
	if (what != NULL && strcmp(what, "seal") == 0) {
		seal_code();
		return false;
	}
	return what != NULL;
}
*/
import "C"
