// memmove() and memcpy() of the static binary on musl, x86-64.
//
// The C library that binary is linked with copies with a plain loop, 16
// bytes at a time behind a chain of branches for what is left, where glibc
// picks a routine for the CPU when it starts. PHP copies memory all the
// time, mostly a few dozen bytes whose number differs from call to call: such
// a copy took 25 to 35 ns there against 4 to 5, and one of a few KiB
// around twice as long. A program that defines a function of libc's gets
// its own: the linker takes libc's only for what is still missing.
//
// The routine uses what every x86-64 CPU has (SSE2), so the binary starts on
// any of them, and nothing is chosen for the CPU but one length. Up to 128
// bytes it loads the first and the last bytes of each half, which may
// overlap in the middle, and stores them: no loop and no branch on the exact
// length. Everything is read before anything is written there, so memmove()
// needs no direction. Longer copies go 64 bytes at a time to an aligned
// destination, forward or, where the destination overlaps the source from
// above, backward, with the first and last bytes loaded before the loop
// runs over them. From 2048 bytes on, where glibc draws the same line for
// 16-byte vectors, a CPU that says its `rep movsb` is fast (ERMS) copies
// with it, unless the two overlap.
//
// Only this build defines it (CAIRO_STATIC_MEMMOVE, from
// scripts/build-static.sh): beside a shared glibc it would stand in front of
// a faster one, and on arm64 musl has a routine in assembly.
// test/memmove_test.go builds this file under other names and checks every
// length and alignment against guard pages.
//
// Nothing here may call out: a compiler can make a call of memcpy() of a
// loop that copies, and that is this function. The loops below are not of
// that kind, and the build and the test both fail if the object has an
// undefined symbol.

#if defined(CAIRO_STATIC_MEMMOVE) && defined(__x86_64__)

#include <cpuid.h>
#include <emmintrin.h>
#include <stddef.h>
#include <stdint.h>

// Unaligned loads and stores of plain integers, for the copies below 16 bytes.
typedef uint64_t __attribute__((may_alias, aligned(1))) u64;
typedef uint32_t __attribute__((may_alias, aligned(1))) u32;
typedef uint16_t __attribute__((may_alias, aligned(1))) u16;

#define LOAD(p) _mm_loadu_si128((const __m128i *)(p))
#define STORE(p, v) _mm_storeu_si128((__m128i *)(p), (v))
#define STORE_ALIGNED(p, v) _mm_store_si128((__m128i *)(p), (v))

#define STRING(name) #name
#define NAMED(name) STRING(name)

// The length from which `rep movsb` copies: none until the CPU has said that
// its own is fast. A copy made before that, by whatever runs ahead of the
// constructors, takes the loop.
__attribute__((visibility("hidden"))) size_t cairo_memmove_rep_min = SIZE_MAX;

#define ERMS (1u << 9) // CPUID leaf 7, EBX: enhanced `rep movsb`

__attribute__((constructor)) static void find_rep_movsb(void)
{
	unsigned int eax, ebx, ecx, edx;

	if (__get_cpuid_max(0, 0) < 7) {
		return;
	}
	__cpuid_count(7, 0, eax, ebx, ecx, edx);
	if (ebx & ERMS) {
		cairo_memmove_rep_min = 2048;
	}
}

static inline void copy_short(unsigned char *d, const unsigned char *s, size_t n)
{
	if (n >= 8) {
		uint64_t first = *(const u64 *)s, last = *(const u64 *)(s + n - 8);
		*(u64 *)d = first;
		*(u64 *)(d + n - 8) = last;
	} else if (n >= 4) {
		uint32_t first = *(const u32 *)s, last = *(const u32 *)(s + n - 4);
		*(u32 *)d = first;
		*(u32 *)(d + n - 4) = last;
	} else if (n >= 2) {
		uint16_t first = *(const u16 *)s, last = *(const u16 *)(s + n - 2);
		*(u16 *)d = first;
		*(u16 *)(d + n - 2) = last;
	} else if (n) {
		*d = *s;
	}
}

// More than 128 bytes to a destination below the source, or apart from it:
// each 64 bytes are stored below what is loaded next.
static void copy_forward(unsigned char *d, const unsigned char *s, size_t n)
{
	__m128i first = LOAD(s);
	__m128i a = LOAD(s + n - 64), b = LOAD(s + n - 48), c = LOAD(s + n - 32), e = LOAD(s + n - 16);
	unsigned char *last = d + n - 64;
	size_t skew = 16 - ((uintptr_t)d & 15);
	unsigned char *to = d + skew;
	const unsigned char *from = s + skew;

	do {
		__m128i w = LOAD(from), x = LOAD(from + 16), y = LOAD(from + 32), z = LOAD(from + 48);
		STORE_ALIGNED(to, w);
		STORE_ALIGNED(to + 16, x);
		STORE_ALIGNED(to + 32, y);
		STORE_ALIGNED(to + 48, z);
		from += 64;
		to += 64;
	} while (to < last);
	STORE(last, a);
	STORE(last + 16, b);
	STORE(last + 32, c);
	STORE(last + 48, e);
	STORE(d, first);
}

// More than 128 bytes to a destination that overlaps the source from above:
// from the end down, each 64 bytes stored above what is loaded next.
static void copy_backward(unsigned char *d, const unsigned char *s, size_t n)
{
	__m128i a = LOAD(s), b = LOAD(s + 16), c = LOAD(s + 32), e = LOAD(s + 48);
	__m128i last = LOAD(s + n - 16);
	size_t skew = (uintptr_t)(d + n) & 15;
	unsigned char *to = d + n - skew;
	const unsigned char *from = s + n - skew;

	while (to > d + 64) {
		from -= 64;
		to -= 64;
		__m128i w = LOAD(from), x = LOAD(from + 16), y = LOAD(from + 32), z = LOAD(from + 48);
		STORE_ALIGNED(to, w);
		STORE_ALIGNED(to + 16, x);
		STORE_ALIGNED(to + 32, y);
		STORE_ALIGNED(to + 48, z);
	}
	STORE(d + n - 16, last);
	STORE(d, a);
	STORE(d + 16, b);
	STORE(d + 32, c);
	STORE(d + 48, e);
}

void *memmove(void *dst, const void *src, size_t n)
{
	unsigned char *d = dst;
	const unsigned char *s = src;

	if (n <= 16) {
		copy_short(d, s, n);
	} else if (n <= 32) {
		__m128i a = LOAD(s), b = LOAD(s + n - 16);
		STORE(d, a);
		STORE(d + n - 16, b);
	} else if (n <= 64) {
		__m128i a = LOAD(s), b = LOAD(s + 16), c = LOAD(s + n - 32), e = LOAD(s + n - 16);
		STORE(d, a);
		STORE(d + 16, b);
		STORE(d + n - 32, c);
		STORE(d + n - 16, e);
	} else if (n <= 128) {
		__m128i a = LOAD(s), b = LOAD(s + 16), c = LOAD(s + 32), e = LOAD(s + 48);
		__m128i f = LOAD(s + n - 64), g = LOAD(s + n - 48), h = LOAD(s + n - 32), i = LOAD(s + n - 16);
		STORE(d, a);
		STORE(d + 16, b);
		STORE(d + 32, c);
		STORE(d + 48, e);
		STORE(d + n - 64, f);
		STORE(d + n - 48, g);
		STORE(d + n - 32, h);
		STORE(d + n - 16, i);
	} else if ((uintptr_t)d - (uintptr_t)s < n) {
		copy_backward(d, s, n);
	} else if (n >= cairo_memmove_rep_min && (uintptr_t)s - (uintptr_t)d >= n) {
		__asm__ volatile("rep movsb" : "+D"(d), "+S"(s), "+c"(n) : : "memory");
	} else {
		copy_forward(d, s, n);
	}
	return dst;
}

void *memcpy(void *restrict dst, const void *restrict src, size_t n) __attribute__((alias(NAMED(memmove))));

#endif
