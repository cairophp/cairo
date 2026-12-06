// check.c: internal/sapi/memmove.c, built under the names tested_memmove and
// tested_memcpy, against a loop that copies byte by byte.
//
// Every copy is made between two buffers that end at a page nobody may
// touch, and again between two that begin behind one: a byte read or written
// outside ends the program. Lengths 0 to 700 from every alignment of source
// and destination, the overlapping moves of every distance up to 200 bytes
// either way, and the long copies, with `rep movsb` and without.

#define _GNU_SOURCE
#include <stddef.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

void *tested_memmove(void *dst, const void *src, size_t n);
void *tested_memcpy(void *restrict dst, const void *restrict src, size_t n);
extern size_t cairo_memmove_rep_min;

typedef void *(*copy_fn)(void *, const void *, size_t);

#define ROOM (1u << 21)

static size_t page;
static unsigned long made;

// ROOM bytes with a page before and a page behind that fault.
static unsigned char *fenced(void)
{
	unsigned char *p = mmap(NULL, ROOM + 2 * page, PROT_NONE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);

	if (p == MAP_FAILED || mprotect(p + page, ROOM, PROT_READ | PROT_WRITE) != 0) {
		perror("mmap");
		_exit(2);
	}
	return p + page;
}

static unsigned char pattern(size_t i, unsigned salt)
{
	return (unsigned char)((i * 131u + salt * 31u + (i >> 8)) ^ 0x5a);
}

static int fail(const char *what, size_t n, size_t a, size_t b)
{
	printf("%s: wrong for a length of %zu (%zu, %zu)\n", what, n, a, b);
	return 1;
}

// One copy of n bytes from s to d, which are apart, with 32 bytes around the
// destination that must stay as they are, where there are that many.
static int apart(copy_fn f, const char *what, unsigned char *d, unsigned char *lowest, unsigned char *end, unsigned char *s, size_t n)
{
	size_t before = (size_t)(d - lowest) < 32 ? (size_t)(d - lowest) : 32;
	size_t after = (size_t)(end - (d + n)) < 32 ? (size_t)(end - (d + n)) : 32;

	for (size_t i = 0; i < n; i++) s[i] = pattern(i, (unsigned)n);
	memset(d - before, 0xa5, before + n + after);
	if (f(d, s, n) != d) return fail(what, n, 0, 0);
	made++;
	for (size_t i = 0; i < n; i++) if (d[i] != pattern(i, (unsigned)n)) return fail(what, n, i, 1);
	for (size_t i = 0; i < before; i++) if (d[-1 - (ptrdiff_t)i] != 0xa5) return fail(what, n, i, 2);
	for (size_t i = 0; i < after; i++) if (d[n + i] != 0xa5) return fail(what, n, i, 3);
	return 0;
}

static int lengths(copy_fn f, const char *what, unsigned char *a, unsigned char *b)
{
	for (size_t n = 0; n <= 700; n++) {
		for (size_t sa = 0; sa < 16; sa++) {
			for (size_t da = 0; da < 16; da++) {
				// Flush against the page behind, then against the page before.
				if (apart(f, what, b + ROOM - n - da, b, b + ROOM, a + ROOM - n - sa, n)) return 1;
				if (apart(f, what, b + da, b, b + ROOM, a + sa, n)) return 1;
			}
		}
	}
	return 0;
}

static int longs(copy_fn f, const char *what, unsigned char *a, unsigned char *b)
{
	static const size_t sizes[] = {701, 1023, 1024, 2047, 2048, 2049, 4095, 4096, 4097, 65535, 65536, 65537, 1000003};

	for (size_t k = 0; k < sizeof sizes / sizeof sizes[0]; k++) {
		for (size_t sa = 0; sa < 16; sa += 3) {
			for (size_t da = 0; da < 16; da += 5) {
				size_t n = sizes[k];
				if (apart(f, what, b + ROOM - n - da, b, b + ROOM, a + ROOM - n - sa, n)) return 1;
				if (apart(f, what, b + da, b, b + ROOM, a + sa, n)) return 1;
			}
		}
	}
	return 0;
}

// Moves inside one buffer: the destination `shift` bytes above or below the source.
static int overlapping(unsigned char *a, unsigned char *want)
{
	static const size_t sizes[] = {1, 2, 3, 7, 8, 9, 15, 16, 17, 31, 32, 33, 63, 64, 65, 127, 128, 129, 130, 191, 192, 193,
		255, 256, 257, 300, 511, 700, 2047, 2048, 2049, 5000, 70000};

	for (size_t k = 0; k < sizeof sizes / sizeof sizes[0]; k++) {
		size_t n = sizes[k];
		for (ptrdiff_t shift = -200; shift <= 200; shift++) {
			for (size_t align = 0; align < 16; align += (n > 300 ? 5 : 1)) {
				size_t span = n + 512;
				unsigned char *base = (align & 1) ? a + ROOM - span : a;
				size_t so = 250 + align, dof = (size_t)((ptrdiff_t)so + shift);

				for (size_t i = 0; i < span; i++) want[i] = base[i] = pattern(i, (unsigned)(n + k));
				for (size_t i = 0; i < n; i++) {
					size_t j = shift > 0 ? n - 1 - i : i; // the byte-by-byte move, in the safe direction
					want[dof + j] = want[so + j];
				}
				if (tested_memmove(base + dof, base + so, n) != base + dof) return fail("memmove", n, (size_t)shift, 0);
				made++;
				if (memcmp(base, want, span) != 0) return fail("overlapping memmove", n, (size_t)(shift + 200), align);
			}
		}
	}
	return 0;
}

int main(void)
{
	static const size_t rep[] = {SIZE_MAX, 2048, 129};
	static unsigned char want[1 << 17];

	page = (size_t)sysconf(_SC_PAGESIZE);
	unsigned char *a = fenced(), *b = fenced();

	for (size_t k = 0; k < sizeof rep / sizeof rep[0]; k++) {
		cairo_memmove_rep_min = rep[k];
		if (lengths(tested_memmove, "memmove", a, b) || lengths(tested_memcpy, "memcpy", a, b)) return 1;
		if (longs(tested_memmove, "memmove", a, b) || longs(tested_memcpy, "memcpy", a, b)) return 1;
		if (overlapping(a, want)) return 1;
	}
	printf("%lu copies\n", made);
	return 0;
}
