// Cairo's own code on huge pages (2 MiB), for `cairo serve`.
//
// The code that a request runs (Cairo's, Go's and PHP's, which is in the
// binary or in libphp.so) is spread over hundreds of pages of 4 KiB, more
// than the CPU's cache of addresses for code holds: 8 to 9% of a Laravel
// request's cycles waited for the walk to one. On huge pages, a Laravel and
// a Symfony page measured 2.4 to 3.6% less CPU, a plain PHP page 1.3 to 2.3%
// (cairophp/benchmarks, IMPROVEMENTS.md, step 60).
//
// The kernel makes huge pages of a file's code when asked only where it was
// built with CONFIG_READ_ONLY_THP_FOR_FS, which none of the kernels measured
// was (MADV_COLLAPSE of the binary's mapping: EINVAL), and by itself only
// where its cache of the file holds pages that large. So the code is copied
// into anonymous memory on huge pages, which then takes the code's place, as
// PHP's opcache.huge_code_pages does for PHP's own SAPIs, unless the kernel
// has it on huge pages already. That memory is the process's own: the static
// binary's 28 MiB of code once more for each server.
//
// A constructor does it, before Go's runtime starts a thread: a thread that
// ran code of a part that is being replaced would find nothing there. Only
// for `cairo serve` (not `cairo php`, nor the binary under the name php), and
// not with --huge-pages=false or CAIRO_HUGE_PAGES=off (or 0, false, no). Whatever fails, the
// code is where it was, as it was or as an exact copy of it.
#if defined(__linux__) && (defined(__x86_64__) || defined(__aarch64__))
#define CAIRO_HUGECODE 1
#endif
// Not under the address sanitizer, whose own mmap() has to see every
// mapping (a build for tests).
#if defined(__has_feature)
#if __has_feature(address_sanitizer)
#undef CAIRO_HUGECODE
#endif
#endif
#ifdef __SANITIZE_ADDRESS__
#undef CAIRO_HUGECODE
#endif

#ifdef CAIRO_HUGECODE

#ifndef _GNU_SOURCE
#define _GNU_SOURCE // mremap()'s flags
#endif
#include <elf.h>
#include <errno.h>
#include <fcntl.h>
#include <stdbool.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <strings.h>
#include <sys/mman.h>
#include <sys/prctl.h>
#include <sys/syscall.h>
#include <unistd.h>

#ifndef MADV_COLLAPSE
#define MADV_COLLAPSE 25 // Linux 6.1
#endif
#ifndef PR_SET_VMA
#define PR_SET_VMA 0x53564d41 // Linux 5.17
#define PR_SET_VMA_ANON_NAME 0
#endif

#define SMALL 4096UL
#define HUGE (512 * SMALL)
#define ARGS_MAX 65536 // of the command line that is read
#define PATH_LINE 4352 // a line of /proc/self/maps with a path of PATH_MAX
#define SECTIONS_MAX 4096 // of a file whose code is looked for
#define CODE (SHF_ALLOC | SHF_EXECINSTR) // a section's flags

// swap() runs while a part of the code is gone, so it sits in a section of
// its own, whose pages are never moved, and calls nothing: its system calls
// are made in place (sys()) and its copy is a loop that the compiler may not
// turn into a call of memcpy() (volatile).
#define SWAP_SECTION __attribute__((section("cairo_hugecode"), noinline))
extern const char __start_cairo_hugecode[] __attribute__((visibility("hidden")));
extern const char __stop_cairo_hugecode[] __attribute__((visibility("hidden")));

// For test/huge_code_test.go: whether to make the move fail after the code is
// gone, which no test could choose otherwise. Only the tests' binary has it
// (test/probe).
extern bool cairo_hugecode_test_fault(void) __attribute__((weak));

static inline __attribute__((always_inline)) long sys(long n, long a, long b, long c, long d, long e, long f)
{
#if defined(__x86_64__)
	register long r10 __asm__("r10") = d;
	register long r8 __asm__("r8") = e;
	register long r9 __asm__("r9") = f;
	long ret;
	__asm__ volatile("syscall"
	                 : "=a"(ret)
	                 : "a"(n), "D"(a), "S"(b), "d"(c), "r"(r10), "r"(r8), "r"(r9)
	                 : "rcx", "r11", "memory");
	return ret;
#else
	register long x8 __asm__("x8") = n;
	register long x0 __asm__("x0") = a;
	register long x1 __asm__("x1") = b;
	register long x2 __asm__("x2") = c;
	register long x3 __asm__("x3") = d;
	register long x4 __asm__("x4") = e;
	register long x5 __asm__("x5") = f;
	__asm__ volatile("svc 0" : "+r"(x0) : "r"(x8), "r"(x1), "r"(x2), "r"(x3), "r"(x4), "r"(x5) : "memory");
	return x0;
#endif
}

static const char lost[] = "cairo: the code could not be put back after a failed move to huge pages\n";

// Puts the copy in the place of the code. Returns 0, or the error of mremap()
// (as -errno) with an exact copy of the code in its place: mremap() can fail
// after it has unmapped the code, so the copy is written there whatever the
// error, which needs no word of the kernel's on what is still mapped. Where
// the kernel refuses that too, the code may never have left (memory that was
// sealed, which nothing replaces): it has not when the kernel takes advice
// for the whole range, which it refuses for a range with a hole, and every
// word there is the copy's. Only otherwise is there no code to go on with.
SWAP_SECTION static long swap(char *copy, char *code, size_t len, bool fault)
{
	long ret;
	if (fault) {
		sys(SYS_munmap, (long)code, (long)len, 0, 0, 0, 0);
		ret = -ENOMEM;
	} else {
		ret = sys(SYS_mremap, (long)copy, (long)len, (long)len, MREMAP_MAYMOVE | MREMAP_FIXED, (long)code, 0);
		if (ret == (long)code) {
			return 0;
		}
	}
	volatile uint64_t *to = (volatile uint64_t *)code;
	const uint64_t *from = (const uint64_t *)copy;
	if (sys(SYS_mmap, (long)code, (long)len, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_FIXED, -1, 0) !=
	    (long)code) {
		if (sys(SYS_madvise, (long)code, (long)len, MADV_NORMAL, 0, 0, 0) != 0) {
			goto gone;
		}
		for (size_t i = 0; i < len / sizeof(uint64_t); i++) {
			if (to[i] != from[i]) {
				goto gone;
			}
		}
		sys(SYS_munmap, (long)copy, (long)len, 0, 0, 0, 0);
		return ret;
	}
	for (size_t i = 0; i < len / sizeof(uint64_t); i++) {
		to[i] = from[i];
	}
	if (sys(SYS_mprotect, (long)code, (long)len, PROT_READ | PROT_EXEC, 0, 0, 0) != 0) {
		goto gone;
	}
	sys(SYS_munmap, (long)copy, (long)len, 0, 0, 0, 0);
	return ret;
gone:
	sys(SYS_write, 2, (long)lost, sizeof(lost) - 1, 0, 0, 0);
	sys(SYS_exit_group, 70, 0, 0, 0, 0, 0);
	return ret;
}

// Moves the code in [from, to), whole huge pages, onto huge pages. Returns 0
// or an errno.
static int move(uintptr_t from, uintptr_t to, bool fault)
{
	size_t len = to - from;
	// Room for the copy and one huge page more has a multiple of 2 MiB inside,
	// where the copy goes; the rest is given back.
	char *room = mmap(NULL, len + HUGE, PROT_READ | PROT_WRITE, MAP_PRIVATE | MAP_ANONYMOUS | MAP_NORESERVE, -1, 0);
	if (room == MAP_FAILED) {
		return errno;
	}
	char *copy = (char *)(((uintptr_t)room + HUGE - 1) & ~(HUGE - 1));
	if (copy > room) {
		munmap(room, copy - room);
	}
	munmap(copy + len, room + HUGE - copy);
	if (madvise(copy, len, MADV_HUGEPAGE) != 0) {
		int err = errno;
		munmap(copy, len);
		return err;
	}
	memcpy(copy, (const void *)from, len);
	// What this leaves on small pages (no free 2 MiB just now, or a kernel
	// before 6.1), the kernel's khugepaged makes huge later.
	madvise(copy, len, MADV_COLLAPSE);
	__builtin___clear_cache(copy, copy + len);
	if (mprotect(copy, len, PROT_READ | PROT_EXEC) != 0) {
		int err = errno;
		munmap(copy, len);
		return err;
	}
	long ret = swap(copy, (char *)from, len, fault);
	if (ret != 0) {
		return (int)-ret;
	}
	prctl(PR_SET_VMA, PR_SET_VMA_ANON_NAME, from, len, "cairo code"); // a name in /proc/PID/maps
	return 0;
}

// Go's strconv.ParseBool, which reads the flag: its true values.
static bool is_true(const char *v)
{
	static const char *const yes[] = {"1", "t", "T", "TRUE", "true", "True"};
	for (size_t i = 0; i < sizeof(yes) / sizeof(yes[0]); i++) {
		if (strcmp(v, yes[i]) == 0) {
			return true;
		}
	}
	return false;
}

// Whether an environment switch says off: 0, off, false or no, in any case,
// as cmd/cairo reads CAIRO_HUGE_PAGES (switchedOff()).
static bool switched_off(const char *v)
{
	return v != NULL && (strcmp(v, "0") == 0 || strcasecmp(v, "off") == 0 || strcasecmp(v, "false") == 0 || strcasecmp(v, "no") == 0);
}

// Whether this process is `cairo serve` with huge pages on, as cmd/cairo
// decides: on unless CAIRO_HUGE_PAGES says off (switched_off()), and the last --huge-pages after
// that, among the arguments after serve up to a "--", where Go reads the
// flags on either side of the server file (oneArgument). This reads no
// flag's value, so a --huge-pages=false that Go takes for the value of the
// flag before it counts here and not there: cmd/cairo asks what was taken
// (cairo_hugecode_asked()) and says so when its own answer is another.
static bool wanted(void)
{
	static char args[ARGS_MAX];
	int fd = open("/proc/self/cmdline", O_RDONLY | O_CLOEXEC);
	if (fd < 0) {
		return false;
	}
	size_t n = 0;
	for (ssize_t got; n < sizeof(args) - 1 && (got = read(fd, args + n, sizeof(args) - 1 - n)) > 0;) {
		n += (size_t)got;
	}
	close(fd);
	args[n] = '\0';
	const char *arg = args, *end = args + n;
	const char *name = strrchr(arg, '/');
	if (strcmp(name != NULL ? name + 1 : arg, "php") == 0) {
		return false;
	}
	arg += strlen(arg) + 1;
	if (arg >= end || (strcmp(arg, "serve") != 0 && strcmp(arg, "run") != 0)) {
		return false;
	}
	bool on = !switched_off(getenv("CAIRO_HUGE_PAGES"));
	for (arg += strlen(arg) + 1; arg < end && strcmp(arg, "--") != 0; arg += strlen(arg) + 1) {
		const char *flag = arg[0] == '-' && arg[1] == '-' ? arg + 2 : arg + 1;
		if (arg[0] != '-' || strncmp(flag, "huge-pages", 10) != 0) {
			continue;
		}
		if (flag[10] == '\0') {
			on = true;
		} else if (flag[10] == '=') {
			on = is_true(flag + 11);
		}
	}
	return on;
}

// Whether the kernel gives anonymous memory huge pages of 2 MiB when asked.
static bool huge_on(void)
{
	if (sysconf(_SC_PAGESIZE) != (long)SMALL) {
		return false; // a huge page is another size
	}
	char line[128];
	int fd = open("/sys/kernel/mm/transparent_hugepage/enabled", O_RDONLY | O_CLOEXEC);
	if (fd < 0) {
		return false;
	}
	ssize_t n = read(fd, line, sizeof(line) - 1);
	close(fd);
	if (n <= 0) {
		return false;
	}
	line[n] = '\0';
	return strstr(line, "[always]") != NULL || strstr(line, "[madvise]") != NULL;
}

// Reads the lines of /proc/self/maps or smaps up to the mapping that holds
// addr, which must be code of a file (not a copy that moved already). False
// when none does. Where path is given, it gets the file's path (empty when the
// line was too long to hold it) and off the offset in the file that the
// mapping begins at.
static bool find_code(FILE *f, uintptr_t addr, uintptr_t *lo, uintptr_t *hi, unsigned long *off, char *path)
{
	char line[PATH_LINE];
	while (fgets(line, sizeof(line), f) != NULL) {
		char *nl = strchr(line, '\n');
		if (nl == NULL) {
			// A path longer than the line: the rest is no line of its own.
			for (int c = 0; c != '\n' && c != EOF;) {
				c = fgetc(f);
			}
		}
		unsigned long from, to, at, inode;
		char perms[5];
		int end = 0;
		if (sscanf(line, "%lx-%lx %4s %lx %*s %lu %n", &from, &to, perms, &at, &inode, &end) == 5 && addr >= from &&
		    addr < to) {
			*lo = from;
			*hi = to;
			if (path != NULL) {
				*off = at;
				path[0] = '\0';
				if (nl != NULL && end > 0) {
					*nl = '\0';
					snprintf(path, PATH_LINE, "%s", line + end);
				}
			}
			return strcmp(perms, "r-xp") == 0 && inode != 0;
		}
	}
	return false;
}

// Where the code is in the mapping [lo, hi) of the file at path, which maps
// the file from offset off: from the first of the file's sections of code to
// the end of the last. Linkers for arm64 put the read-only data in the same
// mapping as the code (amd64's put it in one of its own), and a copy of it
// would be memory that was never measured to gain anything. False where the
// file does not say: the whole mapping is the code then.
static bool code_in(const char *path, uintptr_t lo, uintptr_t hi, unsigned long off, uintptr_t *first, uintptr_t *last)
{
	int fd = path[0] == '/' ? open(path, O_RDONLY | O_CLOEXEC) : -1;
	if (fd < 0) {
		return false;
	}
	Elf64_Ehdr eh;
	bool ok = pread(fd, &eh, sizeof(eh), 0) == (ssize_t)sizeof(eh) && memcmp(eh.e_ident, ELFMAG, SELFMAG) == 0 &&
	          eh.e_ident[EI_CLASS] == ELFCLASS64 && eh.e_shentsize == sizeof(Elf64_Shdr) && eh.e_shnum > 0 &&
	          eh.e_shnum <= SECTIONS_MAX;
	uint64_t size = hi - lo;
	*first = hi;
	*last = lo;
	for (unsigned i = 0; ok && i < eh.e_shnum; i++) {
		Elf64_Shdr sh;
		ok = pread(fd, &sh, sizeof(sh), (off_t)(eh.e_shoff + (uint64_t)i * sizeof(sh))) == (ssize_t)sizeof(sh);
		if (!ok || sh.sh_type == SHT_NOBITS || sh.sh_size == 0 || (sh.sh_flags & CODE) != CODE || sh.sh_offset < off ||
		    sh.sh_offset - off > size || sh.sh_size > size - (sh.sh_offset - off)) {
			continue;
		}
		uintptr_t from = lo + (uintptr_t)(sh.sh_offset - off);
		if (from < *first) {
			*first = from;
		}
		if (from + sh.sh_size > *last) {
			*last = from + sh.sh_size;
		}
	}
	close(fd);
	return ok && *last > *first;
}

// The code mapping that holds addr, cut to whole huge pages: those of its
// code, the last of them with what follows the code in it. False when that
// leaves none.
static bool code_range(uintptr_t addr, uintptr_t *from, uintptr_t *to)
{
	FILE *maps = fopen("/proc/self/maps", "re");
	if (maps == NULL) {
		return false;
	}
	uintptr_t lo = 0, hi = 0, first, last;
	unsigned long off = 0;
	char path[PATH_LINE];
	bool found = find_code(maps, addr, &lo, &hi, &off, path);
	fclose(maps);
	*from = (lo + HUGE - 1) & ~(HUGE - 1);
	*to = hi & ~(HUGE - 1);
	if (found && code_in(path, lo, hi, off, &first, &last)) {
		uintptr_t code_from = first & ~(HUGE - 1), code_to = (last + HUGE - 1) & ~(HUGE - 1);
		*from = code_from > *from ? code_from : *from;
		*to = code_to < *to ? code_to : *to;
	}
	return found && *to > *from;
}

// Whether the kernel maps every 2 MiB of the code in [from, to) as one huge
// page of the binary's file already, as it does where its cache of the file
// holds pages that large (a binary that was just written, on a file system
// with large folios): a copy would cost memory and gain nothing there. A
// byte of each is read first, which maps it as the cache has it.
static bool file_huge(uintptr_t from, uintptr_t to)
{
	for (uintptr_t p = from; p < to; p += HUGE) {
		(void)*(volatile const char *)p;
	}
	FILE *smaps = fopen("/proc/self/smaps", "re");
	if (smaps == NULL) {
		return false;
	}
	uintptr_t lo = 0, hi = 0;
	unsigned long kb = 0;
	if (find_code(smaps, from, &lo, &hi, NULL, NULL)) {
		char line[128];
		// The mapping's fields, up to the last of them.
		while (fgets(line, sizeof(line), smaps) != NULL && strncmp(line, "VmFlags:", 8) != 0 &&
		       sscanf(line, "FilePmdMapped: %lu kB", &kb) != 1) {
		}
	}
	fclose(smaps);
	return kb * 1024 >= to - from;
}

// Moves the code mapping that holds addr, but for the pages of swap(), which
// stay: the code on either side of them moves. Returns 0 or an errno.
static int move_code(uintptr_t addr, bool fault)
{
	uintptr_t from, to;
	if (!code_range(addr, &from, &to) || file_huge(from, to)) {
		return 0;
	}
	uintptr_t keep_from = (uintptr_t)__start_cairo_hugecode & ~(HUGE - 1);
	uintptr_t keep_to = ((uintptr_t)__stop_cairo_hugecode + HUGE - 1) & ~(HUGE - 1);
	uintptr_t parts[2][2] = {
		{from, to < keep_from ? to : keep_from},
		{from > keep_to ? from : keep_to, to},
	};
	for (int i = 0; i < 2; i++) {
		if (parts[i][1] > parts[i][0]) {
			int err = move(parts[i][0], parts[i][1], fault);
			if (err != 0) {
				return err;
			}
		}
	}
	return 0;
}

// PHP's: the binary's own code where PHP is linked in, libphp.so's where it
// is a library of its own (a build against a system's PHP).
extern int php_request_startup(void);

static int asked;

int cairo_hugecode_asked(void)
{
	return asked;
}

__attribute__((constructor)) static void hugecode_startup(void)
{
	asked = wanted();
	if (!asked || !huge_on()) {
		return;
	}
	bool fault = cairo_hugecode_test_fault != NULL && cairo_hugecode_test_fault();
	int err = move_code((uintptr_t)&hugecode_startup, fault);
	if (err == 0) {
		// Where PHP is linked in, its code is in the mapping that just moved,
		// which is no file's any more.
		err = move_code((uintptr_t)&php_request_startup, false);
	}
	if (err != 0) {
		fprintf(stderr, "cairo: the code stays on pages of 4 KiB: %s\n", strerror(err));
	}
}

#endif

#ifndef CAIRO_HUGECODE
int cairo_hugecode_asked(void)
{
	return -1;
}
#endif
