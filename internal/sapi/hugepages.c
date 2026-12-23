#include "hugepages.h"

#include <errno.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

#ifndef MADV_COLLAPSE
#define MADV_COLLAPSE 25 // Linux 6.1
#endif

#define SMALL 4096UL
#define HUGE (512 * SMALL)
// A huge page is made of a chunk with this many of its 512 pages in use.
// The others come with it, as memory that nothing uses yet, and opcache and
// the JIT fill their memory from one end, so only the chunk they are filling
// costs anything: the JIT's code of an app is often less than one chunk, and
// waiting for a full one would leave the hottest memory out.
#define WORTH 128
#define DONE_SLOTS 4096 // 8 GiB of chunks; past that, a chunk is asked for again

// The chunks that are huge pages already, by address: a set with open
// addressing. Asking the kernel again would be right and cost an interrupt
// of every CPU (it drains their page lists for each call).
static uintptr_t done[DONE_SLOTS];
static size_t done_count;

static bool is_done(uintptr_t at)
{
	for (size_t i = (at / HUGE) % DONE_SLOTS; done[i] != 0; i = (i + 1) % DONE_SLOTS) {
		if (done[i] == at) {
			return true;
		}
	}
	return false;
}

static void set_done(uintptr_t at)
{
	if (done_count >= DONE_SLOTS / 2) {
		return;
	}
	size_t i = (at / HUGE) % DONE_SLOTS;
	while (done[i] != 0) {
		i = (i + 1) % DONE_SLOTS;
	}
	done[i] = at;
	done_count++;
}

static bool worth(uintptr_t at)
{
	unsigned char in[HUGE / SMALL];
	if (mincore((void *)at, HUGE, in) != 0) {
		return false;
	}
	size_t used = 0;
	for (size_t i = 0; i < sizeof(in); i++) {
		used += in[i] & 1;
	}
	return used >= WORTH;
}

// The chunks of one mapping. False: the kernel cannot make huge pages.
static bool collapse_mapping(uintptr_t from, uintptr_t to, int *made)
{
	for (uintptr_t at = (from + HUGE - 1) & ~(HUGE - 1); at + HUGE <= to; at += HUGE) {
		if (is_done(at) || !worth(at)) {
			continue;
		}
		if (madvise((void *)at, HUGE, MADV_COLLAPSE) == 0) {
			set_done(at);
			(*made)++;
		} else if (errno == EINVAL) {
			return false; // a kernel before 6.1, or huge pages are off
		}
		// Anything else (no free 2 MiB just now) is tried again at the next pass.
	}
	return true;
}

int cairo_hugepages_collapse(void)
{
	if (sysconf(_SC_PAGESIZE) != (long)SMALL) {
		return -1; // the sizes above are those of 4 KiB pages
	}
	FILE *maps = fopen("/proc/self/maps", "re");
	if (maps == NULL) {
		return -1;
	}
	int made = 0;
	bool can = true;
	char line[512];
	while (can && fgets(line, sizeof(line), maps) != NULL) {
		unsigned long from, to, offset;
		char perms[5];
		// Shared anonymous memory is a mapping of /dev/zero to the kernel. A
		// huge page is 2 MiB of that memory from a multiple of 2 MiB in it, at
		// an address that is one too: a mapping that begins elsewhere has none.
		if (sscanf(line, "%lx-%lx %4s %lx", &from, &to, perms, &offset) == 4 && perms[3] == 's' &&
		    (from - offset) % HUGE == 0 && strstr(line, "/dev/zero (deleted)") != NULL) {
			can = collapse_mapping(from, to, &made);
		}
	}
	fclose(maps);
	return can ? made : -1;
}
