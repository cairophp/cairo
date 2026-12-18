// The binary's mmap() (internal/core/fixedmap.c, built here as tested_mmap)
// refuses what libc's refuses before the system call, and maps the rest.
#include <errno.h>
#include <stdint.h>
#include <stdio.h>
#include <sys/mman.h>

void *tested_mmap(void *addr, size_t len, int prot, int flags, int fd, off_t off);

static int failed;

static void refused(const char *what, void *p, int want)
{
	if (p != MAP_FAILED || errno != want) {
		printf("%s: got %p, errno %d, want MAP_FAILED and %d\n", what, p, errno, want);
		failed = 1;
	}
}

int main(void)
{
	int anon = MAP_PRIVATE | MAP_ANONYMOUS;
	errno = 0;
	refused("an offset that is no multiple of a page", tested_mmap(NULL, 4096, PROT_READ, anon, -1, 1), EINVAL);
	errno = 0;
	refused("a negative offset", tested_mmap(NULL, 4096, PROT_READ, anon, -1, -4096), EINVAL);
	errno = 0;
	refused("a length past PTRDIFF_MAX", tested_mmap(NULL, (size_t)PTRDIFF_MAX + 1, PROT_READ, anon, -1, 0), ENOMEM);
	char *p = tested_mmap(NULL, 8192, PROT_READ | PROT_WRITE, anon, -1, 0);
	if (p == MAP_FAILED) {
		printf("a page of anonymous memory was refused: errno %d\n", errno);
		return 1;
	}
	p[0] = p[8191] = 1;
	munmap(p, 8192);
	if (failed) {
		return 1;
	}
	printf("mmap refuses what libc refuses and maps the rest\n");
	return 0;
}
