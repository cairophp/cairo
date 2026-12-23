// A mapping at a fixed address that PHP asks for while it starts.
//
// opcache wants its shared memory, which holds the JIT's code, near PHP's
// own code. It reads the map of the process (/proc/self/maps) for a gap
// there and then maps into the gap with MAP_FIXED, which replaces
// whatever is mapped at that address. In a process of one thread nothing
// can be. Here other threads run, Go's, and what one of them maps between
// the two steps (a new thread's malloc arena, its stack) the kernel puts
// in the gap that opcache found, because both look for the highest free
// one. opcache then mapped over it: the thread's memory was zeroes from
// then on, and the process crashed or hung at the thread's next
// allocation.
//
// So the binary defines mmap(), which a library's call finds before
// libc's (as _exit() in hardlimit.c). While PHP starts on the calling
// thread, a shared anonymous mapping at a fixed address, which is how
// opcache asks, is made with MAP_FIXED_NOREPLACE: the kernel refuses an
// address that is taken, and opcache then maps where there is room, as it
// does when it finds no gap. Every other call is the system call.
//
// Shared anonymous memory that is asked for then with no address (opcache
// without its JIT, a cache of another extension) is given one that is a
// multiple of 2 MiB: the kernel can map such memory with huge pages only
// where the mapping begins at a multiple of their size, and puts it there
// by itself only where an administrator turned huge pages on for shared
// memory. opcache's own hint for the JIT is such a multiple already.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <stddef.h>
#include <stdint.h>
#include <sys/mman.h>
#include <sys/syscall.h>
#include <unistd.h>

#include "fixedmap.h"

#ifndef MAP_FIXED_NOREPLACE
#define MAP_FIXED_NOREPLACE 0x100000
#endif

#ifndef MAP_32BIT
#define MAP_32BIT 0 // x86-64 alone has it
#endif

#define AS_OPCACHE (MAP_SHARED | MAP_ANONYMOUS | MAP_FIXED)
#define SHARED_ANON (MAP_SHARED | MAP_ANONYMOUS)
// A place is asked for, or the pages are huge ones already.
#define PLACED (MAP_FIXED | MAP_FIXED_NOREPLACE | MAP_HUGETLB)
#define HUGE_PAGE ((size_t)2 << 20)

static __thread int guarded;

void cairo_fixedmap_guard(int on)
{
	guarded = on;
}

// Not under the address sanitizer, whose own mmap() has to see every
// mapping (a build for tests).
#if defined(__has_feature)
#if __has_feature(address_sanitizer)
#define CAIRO_FIXEDMAP_OFF 1
#endif
#endif
#ifdef __SANITIZE_ADDRESS__
#define CAIRO_FIXEDMAP_OFF 1
#endif

#ifndef CAIRO_FIXEDMAP_OFF

// The mapping at a multiple of 2 MiB, or MAP_FAILED when there is no room
// for it so. Room for it and one huge page more is reserved first, which
// has such a multiple wherever it is and is this call's own: the mapping
// replaces a part of it and nothing of anybody's, and the rest is given
// back. MAP_32BIT is kept, so memory that was asked for below 2 GiB (for
// the JIT's short jumps) is there.
static void *at_huge_page(size_t len, int prot, int flags, int fd, off_t off)
{
	size_t page = (size_t)sysconf(_SC_PAGESIZE);
	if (len > SIZE_MAX - HUGE_PAGE - page) {
		return MAP_FAILED;
	}
	len = (len + page - 1) & ~(page - 1);
	size_t room_len = len + HUGE_PAGE;
	char *room = (char *)syscall(SYS_mmap, NULL, room_len, PROT_NONE,
		MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE | (flags & MAP_32BIT), -1, 0);
	if (room == MAP_FAILED) {
		return MAP_FAILED;
	}
	char *at = (char *)(((uintptr_t)room + HUGE_PAGE - 1) & ~(uintptr_t)(HUGE_PAGE - 1));
	if ((void *)syscall(SYS_mmap, at, len, prot, flags | MAP_FIXED, fd, off) == MAP_FAILED) {
		munmap(room, room_len);
		return MAP_FAILED;
	}
	if (at > room) {
		munmap(room, (size_t)(at - room));
	}
	if (at + len < room + room_len) {
		munmap(at + len, (size_t)(room + room_len - (at + len)));
	}
	return at;
}

// The system call, with what libc's mmap() checks first (musl's, which the
// static binary would have had; glibc's checks the offset too): an offset
// that is no multiple of a page, or negative, and a length past
// PTRDIFF_MAX, which no pointer arithmetic of the caller survives, and the
// EPERM that some kernels give for memory they have no room for. Not musl's
// wait for a process-shared barrier before a MAP_FIXED mapping, which is
// internal to musl.
static void *system_mmap(void *addr, size_t len, int prot, int flags, int fd, off_t off)
{
	if (off < 0 || (off & 4095) != 0) {
		errno = EINVAL;
		return MAP_FAILED;
	}
	if (len >= PTRDIFF_MAX) {
		errno = ENOMEM;
		return MAP_FAILED;
	}
	void *p = (void *)syscall(SYS_mmap, addr, len, prot, flags, fd, off);
	if (p == MAP_FAILED && errno == EPERM && addr == NULL && (flags & MAP_ANONYMOUS) && !(flags & MAP_FIXED)) {
		errno = ENOMEM;
	}
	return p;
}

void *mmap(void *addr, size_t len, int prot, int flags, int fd, off_t off)
{
	if (guarded && addr == NULL && len >= HUGE_PAGE && (flags & SHARED_ANON) == SHARED_ANON && !(flags & PLACED)) {
		void *p = at_huge_page(len, prot, flags, fd, off);
		if (p != MAP_FAILED) {
			return p;
		}
	}
	if (!guarded || (flags & AS_OPCACHE) != AS_OPCACHE) {
		return system_mmap(addr, len, prot, flags, fd, off);
	}
	void *p = system_mmap(addr, len, prot, (flags & ~MAP_FIXED) | MAP_FIXED_NOREPLACE, fd, off);
	if (p != MAP_FAILED && p != addr) {
		// A kernel before 4.17 does not know the flag and took the
		// address for a hint.
		munmap(p, len);
		errno = EEXIST;
		return MAP_FAILED;
	}
	return p;
}

static void *asked_as_opcache(void *addr, size_t len, int guard)
{
	cairo_fixedmap_guard(guard);
	void *p = mmap(addr, len, PROT_READ | PROT_WRITE, AS_OPCACHE, -1, 0);
	int err = errno;
	cairo_fixedmap_guard(0);
	errno = err;
	return p;
}

int cairo_fixedmap_probe(void)
{
	size_t len = (size_t)sysconf(_SC_PAGESIZE);
	char *page = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
	if (page == MAP_FAILED) {
		return -1;
	}
	int seen = 0;
	page[0] = 'x';
	if (asked_as_opcache(page, len, 1) == MAP_FAILED && errno == EEXIST && page[0] == 'x') {
		seen |= 1;
	}
	if (asked_as_opcache(page, len, 0) == (void *)page && page[0] == 0) {
		seen |= 4;
	}
	// An address that is free: the one just given back, unless another
	// thread was given it meanwhile.
	for (int tries = 0; tries < 8 && !(seen & 2); tries++) {
		munmap(page, len);
		if (asked_as_opcache(page, len, 1) == (void *)page) {
			seen |= 2;
		} else if ((page = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0)) == MAP_FAILED) {
			return -1;
		}
	}
	munmap(page, len);
	return seen;
}

int cairo_fixedmap_probe_shared(size_t len, int guard)
{
	cairo_fixedmap_guard(guard);
	char *p = mmap(NULL, len, PROT_READ | PROT_WRITE, MAP_SHARED | MAP_ANONYMOUS, -1, 0);
	cairo_fixedmap_guard(0);
	if (p == MAP_FAILED) {
		return -1;
	}
	// Every page of it is there, and the pages around it are nobody's.
	size_t page = (size_t)sysconf(_SC_PAGESIZE);
	p[0] = 'x';
	p[len - 1] = 'x';
	int seen = (uintptr_t)p % HUGE_PAGE == 0 ? 1 : 0;
	unsigned char in;
	if (mincore(p + ((len + page - 1) & ~(page - 1)), page, &in) != 0 && errno == ENOMEM) {
		seen |= 2;
	}
	munmap(p, len);
	return seen;
}

#else

int cairo_fixedmap_probe(void)
{
	return -2;
}

int cairo_fixedmap_probe_shared(size_t len, int guard)
{
	(void)len;
	(void)guard;
	return -2;
}

#endif
