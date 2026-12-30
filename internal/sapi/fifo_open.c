// Opening a named pipe suspends the fiber that opens it and no other. The
// system's open() of one waits until the other side opens it too, for as
// long as that takes, and no descriptor is there yet that a loop could
// watch. So where one of PHP's own functions opens a file by its name
// (fopen(), file_get_contents(), ...), and the file is a named pipe, the
// fiber waits here until the other side has come, and then PHP opens the
// file, which waits for nothing any more.
//
// The kernel has no way to ask whether the other side is there but to be a
// side of the pipe: an open() for writing that does not wait fails while
// nobody reads, and an end for reading is held open meanwhile, which lets
// the writer that waits for a reader through, as PHP's own open() would.
// Not the system's open() on a thread of Go's: nothing ends it for a fiber
// that gave up, but another open() of the same pipe.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <sys/stat.h>
#include <unistd.h>

#include <php.h>
#include <php_streams.h>

#include "hooks.h"
#include "nonblock.h"
#include "own.h"

static const php_stream_wrapper_ops *plain;   // PHP's own, for files
static php_stream_wrapper_ops hooked;

// Whether a side that writes has opened the pipe behind end since end was
// opened: what it wrote is there, it came and went (poll() tells both), or
// it is there and wrote nothing yet, which only a read tells that takes
// nothing, tee(): it finds the pipe empty, not ended. taken is a pipe for
// what tee() copies.
static bool writer_came(int end, int taken)
{
	struct pollfd p = {.fd = end, .events = POLLIN};
	if (poll(&p, 1, 0) != 0) {
		return true;
	}
	return tee(end, taken, 1, SPLICE_F_NONBLOCK) != 0;   // and where the kernel has no tee()
}

// Waits for a side that writes. The end that it returns is open for
// reading; -1 where there is none. *w is what the last wait did.
static int until_written(const char *path, int *w)
{
	int copy[2];
	if (pipe2(copy, O_CLOEXEC | O_NONBLOCK) != 0) {
		return -1;
	}
	int end = VCWD_OPEN(path, O_RDONLY | O_NONBLOCK | O_CLOEXEC);
	for (int ms = 1; end >= 0 && !writer_came(end, copy[1]); ms = ms < 16 ? ms * 2 : 16) {
		struct pollfd p = {.fd = end, .events = POLLIN};
		*w = nb_park(&p, 1, ms, NB_RAW);
		if (*w == NB_DECLINED || *w == NB_ENDED) {
			break;
		}
	}
	close(copy[0]);
	close(copy[1]);
	return end;
}

// Waits for a side that reads: the end it returns is open for writing.
static int until_read(const char *path, int *w)
{
	for (int ms = 1;; ms = ms < 16 ? ms * 2 : 16) {
		int end = VCWD_OPEN(path, O_WRONLY | O_NONBLOCK | O_CLOEXEC);
		if (end >= 0 || errno != ENXIO) {
			return end;
		}
		*w = nb_park(NULL, 0, ms, NB_RAW);
		if (*w == NB_DECLINED || *w == NB_ENDED) {
			return -1;
		}
	}
}

// Whether PHP's open() of path would wait for the other side of a pipe
// here, where a fiber can.
static bool waits(const char *path, int flags, int options)
{
	struct stat st;
	return (flags & (O_NONBLOCK | O_RDWR | O_EXCL)) == 0 && nb_listed_sleep() != 0 && cairo_hook_parks()
		&& VCWD_STAT(path, &st) == 0 && S_ISFIFO(st.st_mode)
		&& ((options & STREAM_DISABLE_OPEN_BASEDIR) || php_check_open_basedir_ex(path, 0) == 0);
}

static php_stream *open_plain(php_stream_wrapper *wrapper, const char *path, const char *mode, int options,
	zend_string **opened_path, php_stream_context *context STREAMS_DC)
{
	int flags = 0;
	if (php_stream_parse_fopen_modes(mode, &flags) != SUCCESS || !waits(path, flags, options)) {
		return plain->stream_opener(wrapper, path, mode, options, opened_path, context STREAMS_REL_CC);
	}
	int w = NB_READY;
	int end = (flags & O_ACCMODE) == O_WRONLY ? until_read(path, &w) : until_written(path, &w);
	php_stream *stream = NULL;
	if (w != NB_ENDED) {
		// The other side may be gone again by now, and PHP's open() would
		// wait for the next one: both sides are here until it is through.
		int both = end >= 0 && w != NB_DECLINED ? VCWD_OPEN(path, O_RDWR | O_NONBLOCK | O_CLOEXEC) : -1;
		stream = plain->stream_opener(wrapper, path, mode, options, opened_path, context STREAMS_REL_CC);
		if (both >= 0) {
			close(both);
		}
	}
	if (end >= 0) {
		close(end);
	}
	return stream;
}

static void startup(void)
{
	plain = php_plain_files_wrapper.wops;
	hooked = *plain;
	hooked.stream_opener = open_plain;
	php_plain_files_wrapper.wops = &hooked;
}

const cairo_extension cairo_fifo_open = {.startup = startup};
