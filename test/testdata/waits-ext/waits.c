// A PHP extension for the tests of App::nonBlocking() and of streams that
// fibers share: the waits that no function of PHP's own makes, and an
// object that waits when it goes. nonblocking_ext_test.go builds it with
// the C compiler and loads it into the server it tests.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <poll.h>
#include <pthread.h>
#include <stddef.h>
#include <sys/epoll.h>
#include <sys/socket.h>
#include <sys/timerfd.h>
#include <unistd.h>

#include <php.h>
#include <zend_exceptions.h>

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

// A library with a lock of its own, kept across its wait, and one with a
// pool of one session, waited for on a condition.
static pthread_mutex_t library_lock = PTHREAD_MUTEX_INITIALIZER;
static pthread_mutex_t pool_lock = PTHREAD_MUTEX_INITIALIZER;
static pthread_cond_t pool_free = PTHREAD_COND_INITIALIZER;
static bool pool_taken;

// waits_locked(int $ms, bool $pool = false): void
// Waits $ms as a library waits for its server: holding its lock, or with
// $pool holding the one session of its pool.
PHP_FUNCTION(waits_locked)
{
	zend_long ms;
	bool pool = false;
	ZEND_PARSE_PARAMETERS_START(1, 2)
		Z_PARAM_LONG(ms)
		Z_PARAM_OPTIONAL
		Z_PARAM_BOOL(pool)
	ZEND_PARSE_PARAMETERS_END();
	if (!pool) {
		pthread_mutex_lock(&library_lock);
		poll(NULL, 0, (int)ms);
		pthread_mutex_unlock(&library_lock);
		return;
	}
	pthread_mutex_lock(&pool_lock);
	while (pool_taken) {
		pthread_cond_wait(&pool_free, &pool_lock);
	}
	pool_taken = true;
	pthread_mutex_unlock(&pool_lock);
	poll(NULL, 0, (int)ms);
	pthread_mutex_lock(&pool_lock);
	pool_taken = false;
	pthread_cond_signal(&pool_free);
	pthread_mutex_unlock(&pool_lock);
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_waits_locked, 0, 1, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO(0, ms, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, pool, _IS_BOOL, 0)
ZEND_END_ARG_INFO()

// Connects to $ip:$port, or returns -1 with errno.
static int connected(const char *ip, zend_long port)
{
	struct sockaddr_in to = {.sin_family = AF_INET, .sin_port = htons((uint16_t)port)};
	if (port < 1 || port > 65535 || inet_pton(AF_INET, ip, &to.sin_addr) != 1) {
		errno = EINVAL;
		return -1;
	}
	int fd = socket(AF_INET, SOCK_STREAM | SOCK_CLOEXEC, 0);
	if (fd >= 0 && connect(fd, (struct sockaddr *)&to, sizeof(to)) != 0) {
		close(fd);
		return -1;
	}
	return fd;
}

// waits_open(string $ip, int $port): resource|false
// A stream of the extension's own, as an ssh2 channel is: PHP's stream
// functions read it, and what reads below is the extension, with recv()
// on the connection it made here.
static ssize_t own_read(php_stream *stream, char *buf, size_t count)
{
	ssize_t n = recv((int)(intptr_t)stream->abstract, buf, count, 0);
	if (n == 0) {
		stream->eof = 1;
	}
	return n;
}

static ssize_t own_write(php_stream *stream, const char *buf, size_t count)
{
	return send((int)(intptr_t)stream->abstract, buf, count, MSG_NOSIGNAL);
}

static int own_close(php_stream *stream, int close_handle)
{
	return close_handle ? close((int)(intptr_t)stream->abstract) : 0;
}

static int own_flush(php_stream *stream)
{
	return 0;
}

static const php_stream_ops own_ops = {own_write, own_read, own_close, own_flush, "waits", NULL, NULL, NULL, NULL};

PHP_FUNCTION(waits_open)
{
	char *ip;
	size_t ip_len;
	zend_long port;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_STRING(ip, ip_len)
		Z_PARAM_LONG(port)
	ZEND_PARSE_PARAMETERS_END();
	int fd = connected(ip, port);
	if (fd < 0) {
		RETURN_FALSE;
	}
	php_stream *stream = php_stream_alloc(&own_ops, (void *)(intptr_t)fd, NULL, "r+");
	php_stream_to_zval(stream, return_value);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_waits_open, 0, 0, 2)
	ZEND_ARG_TYPE_INFO(0, ip, IS_STRING, 0)
	ZEND_ARG_TYPE_INFO(0, port, IS_LONG, 0)
ZEND_END_ARG_INFO()

// class WaitsFarewell: a connection that says goodbye when it goes, as the
// client of a broker does: its free handler sends a line and waits for the
// server's answer before it closes.
typedef struct {
	int fd;
	zend_object std;
} farewell;

static zend_object_handlers farewell_handlers;

static void farewell_free(zend_object *obj)
{
	farewell *f = (farewell *)((char *)obj - offsetof(farewell, std));
	if (f->fd >= 0) {
		char answer[16];
		if (send(f->fd, "bye\n", 4, MSG_NOSIGNAL) == 4) {
			(void)!recv(f->fd, answer, sizeof(answer), 0);
		}
		close(f->fd);
	}
	zend_object_std_dtor(obj);
}

// The handlers are set here, as most extensions do: the class does not say
// which ones its objects have.
static zend_object *farewell_new(zend_class_entry *ce)
{
	farewell *f = zend_object_alloc(sizeof(*f), ce);
	f->fd = -1;
	zend_object_std_init(&f->std, ce);
	object_properties_init(&f->std, ce);
	f->std.handlers = &farewell_handlers;
	return &f->std;
}

// WaitsFarewell::__construct(string $ip, int $port)
PHP_METHOD(WaitsFarewell, __construct)
{
	char *ip;
	size_t ip_len;
	zend_long port;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_STRING(ip, ip_len)
		Z_PARAM_LONG(port)
	ZEND_PARSE_PARAMETERS_END();
	farewell *f = (farewell *)((char *)Z_OBJ_P(ZEND_THIS) - offsetof(farewell, std));
	int fd = f->fd >= 0 ? -1 : connected(ip, port);
	if (fd < 0) {
		zend_throw_exception(NULL, "WaitsFarewell: no connection, or connected already", 0);
		RETURN_THROWS();
	}
	f->fd = fd;
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_farewell_construct, 0, 0, 2)
	ZEND_ARG_TYPE_INFO(0, ip, IS_STRING, 0)
	ZEND_ARG_TYPE_INFO(0, port, IS_LONG, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry farewell_methods[] = {
	PHP_ME(WaitsFarewell, __construct, arginfo_farewell_construct, ZEND_ACC_PUBLIC)
	PHP_FE_END
};

static PHP_MINIT_FUNCTION(waits)
{
	zend_class_entry ce;
	INIT_CLASS_ENTRY(ce, "WaitsFarewell", farewell_methods);
	zend_register_internal_class(&ce)->create_object = farewell_new;
	memcpy(&farewell_handlers, &std_object_handlers, sizeof(farewell_handlers));
	farewell_handlers.offset = offsetof(farewell, std);
	farewell_handlers.free_obj = farewell_free;
	farewell_handlers.clone_obj = NULL;
	return SUCCESS;
}

static const zend_function_entry waits_functions[] = {
	PHP_FE(waits_record_lock, arginfo_waits_record_lock)
	PHP_FE(waits_epoll, arginfo_waits_epoll)
	PHP_FE(waits_line, arginfo_waits_line)
	PHP_FE(waits_poll, arginfo_waits_poll)
	PHP_FE(waits_open, arginfo_waits_open)
	PHP_FE(waits_locked, arginfo_waits_locked)
	PHP_FE_END
};

zend_module_entry waits_module_entry = {
	STANDARD_MODULE_HEADER,
	"waits",
	waits_functions,
	PHP_MINIT(waits), NULL, NULL, NULL, NULL,
	"1",
	STANDARD_MODULE_PROPERTIES
};

ZEND_GET_MODULE(waits)
