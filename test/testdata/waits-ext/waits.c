// A PHP extension for the tests of App::nonBlocking() and of streams that
// fibers share: the waits that no function of PHP's own makes. nonblocking_ext_test.go builds it with the C
// compiler and loads it into the server it tests.

#include <errno.h>
#include <fcntl.h>
#include <poll.h>
#include <sys/epoll.h>
#include <sys/timerfd.h>
#include <unistd.h>

#include <php.h>

// waits_record_lock(resource $stream, bool $lockf = false): int
// Takes a write lock of the process on the whole file of $stream, waiting
// for whoever holds one: with fcntl(F_SETLKW), or with lockf(). Returns 0,
// or the errno.
PHP_FUNCTION(waits_record_lock)
{
	zval *zstream;
	bool with_lockf = false;
	php_stream *stream;
	int fd;
	ZEND_PARSE_PARAMETERS_START(1, 2)
		Z_PARAM_RESOURCE(zstream)
		Z_PARAM_OPTIONAL
		Z_PARAM_BOOL(with_lockf)
	ZEND_PARSE_PARAMETERS_END();
	php_stream_from_zval(stream, zstream);
	if (php_stream_cast(stream, PHP_STREAM_AS_FD, (void **)&fd, 0) != SUCCESS) {
		RETURN_LONG(EBADF);
	}
	struct flock lock = {.l_type = F_WRLCK, .l_whence = SEEK_SET};
	int r = with_lockf ? lockf(fd, F_LOCK, 0) : fcntl(fd, F_SETLKW, &lock);
	RETURN_LONG(r == 0 ? 0 : errno);
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_waits_record_lock, 0, 1, IS_LONG, 0)
	ZEND_ARG_INFO(0, stream)
	ZEND_ARG_TYPE_INFO(0, lockf, _IS_BOOL, 0)
ZEND_END_ARG_INFO()

// waits_epoll(int $ms): int
// Waits in an epoll of its own, as an event library does, for a timer that
// fires after $ms. Returns how many events epoll_wait() reported, or minus
// the errno.
PHP_FUNCTION(waits_epoll)
{
	zend_long ms;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(ms)
	ZEND_PARSE_PARAMETERS_END();
	if (ms < 1 || ms > 10000) {
		RETURN_LONG(-EINVAL);
	}
	int ep = epoll_create1(EPOLL_CLOEXEC);
	int timer = timerfd_create(CLOCK_MONOTONIC, TFD_CLOEXEC);
	struct itimerspec after = {.it_value = {.tv_sec = ms / 1000, .tv_nsec = (ms % 1000) * 1000000}};
	struct epoll_event ev = {.events = EPOLLIN};
	int r = -1;
	if (ep >= 0 && timer >= 0 && timerfd_settime(timer, 0, &after, NULL) == 0
		&& epoll_ctl(ep, EPOLL_CTL_ADD, timer, &ev) == 0) {
		r = epoll_wait(ep, &ev, 1, 20000);
	}
	int err = errno;
	if (timer >= 0) {
		close(timer);
	}
	if (ep >= 0) {
		close(ep);
	}
	RETURN_LONG(r >= 0 ? r : -err);
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_waits_epoll, 0, 1, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, ms, IS_LONG, 0)
ZEND_END_ARG_INFO()

// waits_line(resource $stream): string|false
// Reads a line of $stream as the client of a server does that keeps its
// connection in a stream: when the read fails it gives the connection up
// and closes the stream, whatever exception is on its way.
PHP_FUNCTION(waits_line)
{
	zval *zstream;
	php_stream *stream;
	size_t len;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_RESOURCE(zstream)
	ZEND_PARSE_PARAMETERS_END();
	php_stream_from_zval(stream, zstream);
	char *line = php_stream_get_line(stream, NULL, 0, &len);
	if (line == NULL) {
		php_stream_free(stream, PHP_STREAM_FREE_KEEP_RSRC | PHP_STREAM_FREE_CLOSE);
		RETURN_FALSE;
	}
	RETVAL_STRINGL(line, len);
	efree(line);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_waits_line, 0, 0, 1)
	ZEND_ARG_INFO(0, stream)
ZEND_END_ARG_INFO()

// waits_poll(resource $stream, int $ms): int
// Waits for the connection of $stream as a library waits for its own: in
// poll() on the descriptor, for $ms at most. Returns what poll() did, or
// minus the errno.
PHP_FUNCTION(waits_poll)
{
	zval *zstream;
	zend_long ms;
	php_stream *stream;
	int fd;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_RESOURCE(zstream)
		Z_PARAM_LONG(ms)
	ZEND_PARSE_PARAMETERS_END();
	php_stream_from_zval(stream, zstream);
	if (ms < 0 || ms > 10000 || php_stream_cast(stream, PHP_STREAM_AS_FD, (void **)&fd, 0) != SUCCESS) {
		RETURN_LONG(-EBADF);
	}
	struct pollfd p = {.fd = fd, .events = POLLIN};
	int r = poll(&p, 1, (int)ms);
	RETURN_LONG(r >= 0 ? r : -errno);
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_waits_poll, 0, 2, IS_LONG, 0)
	ZEND_ARG_INFO(0, stream)
	ZEND_ARG_TYPE_INFO(0, ms, IS_LONG, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry waits_functions[] = {
	PHP_FE(waits_record_lock, arginfo_waits_record_lock)
	PHP_FE(waits_epoll, arginfo_waits_epoll)
	PHP_FE(waits_line, arginfo_waits_line)
	PHP_FE(waits_poll, arginfo_waits_poll)
	PHP_FE_END
};

zend_module_entry waits_module_entry = {
	STANDARD_MODULE_HEADER,
	"waits",
	waits_functions,
	NULL, NULL, NULL, NULL, NULL,
	"1",
	STANDARD_MODULE_PROPERTIES
};

ZEND_GET_MODULE(waits)
