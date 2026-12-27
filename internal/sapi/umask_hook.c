// umask() for a process of threads. The umask is the process's, and the
// system has no call that only reads it: PHP reads it by setting another for
// a moment (umask(077), then the one that was), in umask() with an argument
// and without and for the mode of an upload it moved. Two threads that do so
// at once each take the other's 077 for the one that was, and the process
// keeps it. Here a read sets nothing, and umask() with an argument is the
// one call that sets it and tells what was.

#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

#include <php.h>
#include <ext/standard/basic_functions.h>
#include "umask_hook.h"
#include "own.h"

// The kernel tells the umask, since Linux 4.7, in the thread's status; only
// where it does not is it read PHP's way.
mode_t cairo_umask_now(void)
{
	char status[256];
	int fd = open("/proc/thread-self/status", O_RDONLY | O_CLOEXEC);
	ssize_t n = fd < 0 ? -1 : read(fd, status, sizeof(status) - 1);
	if (fd >= 0) {
		close(fd);
	}
	if (n > 0) {
		status[n] = '\0';
		const char *line = strstr(status, "\nUmask:");
		unsigned int mask;
		if (line != NULL && sscanf(line + sizeof("\nUmask:") - 1, "%o", &mask) == 1) {
			return (mode_t)(mask & 0777);
		}
	}
	mode_t mask = umask(077);
	umask(mask);
	return mask;
}

// umask(?int $mask = null): int, as PHP has it. The umask that PHP puts back
// when its request ends is noted where the call sets one: a read changed
// nothing that would have to be put back.
ZEND_NAMED_FUNCTION(cairo_hook_umask)
{
	zend_long mask = 0;
	bool read_only = true;
	ZEND_PARSE_PARAMETERS_START(0, 1)
		Z_PARAM_OPTIONAL
		Z_PARAM_LONG_OR_NULL(mask, read_only)
	ZEND_PARSE_PARAMETERS_END();

	if (read_only) {
		RETURN_LONG(cairo_umask_now());
	}
	mode_t was = umask((mode_t)mask);
	if (BG(umask) == -1) {
		BG(umask) = (int)was;
	}
	RETURN_LONG(was);
}
