// A time of day that a test sets, for the process that loads this library
// before its others (LD_PRELOAD): the C library's callers there, which are
// PHP and Cairo's C code, read the system's clock and the nanoseconds that
// the file CAIRO_TEST_CLOCK names holds (an int64, which the test's app
// writes). Go asks the kernel itself and reads the system's clock. So a
// time of day that Go wrote and PHP reads against its clock is off by what
// the file says, which is what both sides see when the system's clock is
// set between the two: no test can set that one.

#define _GNU_SOURCE
#include <dlfcn.h>
#include <fcntl.h>
#include <stdint.h>
#include <stdlib.h>
#include <sys/mman.h>
#include <sys/time.h>
#include <time.h>
#include <unistd.h>

static const int64_t none;
static const int64_t *ahead = &none;

__attribute__((constructor)) static void map(void)
{
	const char *file = getenv("CAIRO_TEST_CLOCK");
	int fd = file == NULL ? -1 : open(file, O_RDONLY | O_CLOEXEC);
	if (fd < 0) {
		return;
	}
	void *at = mmap(NULL, sizeof(*ahead), PROT_READ, MAP_SHARED, fd, 0);
	if (at != MAP_FAILED) {
		ahead = at;
	}
	close(fd);
}

static int system_clock(clockid_t clock, struct timespec *ts)
{
	static int (*next)(clockid_t, struct timespec *);
	if (next == NULL) {
		next = (int (*)(clockid_t, struct timespec *))dlsym(RTLD_NEXT, "clock_gettime");
	}
	return next(clock, ts);
}

int clock_gettime(clockid_t clock, struct timespec *ts)
{
	int r = system_clock(clock, ts);
	if (r != 0 || (clock != CLOCK_REALTIME && clock != CLOCK_REALTIME_COARSE)) {
		return r;
	}
	int64_t ns = (int64_t)ts->tv_sec * 1000000000 + ts->tv_nsec + __atomic_load_n(ahead, __ATOMIC_RELAXED);
	ts->tv_sec = ns / 1000000000;
	ts->tv_nsec = ns % 1000000000;
	return 0;
}

int gettimeofday(struct timeval *restrict tv, void *restrict zone)
{
	(void)zone;
	struct timespec ts;
	if (clock_gettime(CLOCK_REALTIME, &ts) != 0) {
		return -1;
	}
	tv->tv_sec = ts.tv_sec;
	tv->tv_usec = ts.tv_nsec / 1000;
	return 0;
}

time_t time(time_t *out)
{
	struct timespec ts;
	clock_gettime(CLOCK_REALTIME, &ts);
	if (out != NULL) {
		*out = ts.tv_sec;
	}
	return ts.tv_sec;
}
