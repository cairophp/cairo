// A PHP extension for the tests of App::nonBlocking() and of streams that
// fibers share: the waits that no function of PHP's own makes (and those
// of sysvsem and sysvmsg, which the tests' PHP is built without), an
// object that waits when it goes, a PDO driver whose objects do, and a
// connection that several objects share.
// nonblocking_ext_test.go builds it with the C compiler and loads it into
// the server it tests.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <arpa/inet.h>
#include <errno.h>
#include <fcntl.h>
#include <netinet/in.h>
#include <poll.h>
#include <stddef.h>
#include <sys/epoll.h>
#include <sys/ipc.h>
#include <sys/msg.h>
#include <sys/sem.h>
#include <sys/socket.h>
#include <sys/timerfd.h>
#include <unistd.h>

#include <php.h>
#include <ext/pdo/php_pdo_driver.h>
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

// waits_poll_fd(int $fd, int $ms): int. poll() for urgent data, which never
// comes, on a descriptor by its number: a wait beside whoever owns it.
PHP_FUNCTION(waits_poll_fd)
{
	zend_long fd, ms;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_LONG(fd)
		Z_PARAM_LONG(ms)
	ZEND_PARSE_PARAMETERS_END();
	if (fd < 0 || fd > INT_MAX || ms < 0 || ms > 10000) {
		RETURN_LONG(-EBADF);
	}
	struct pollfd p = {.fd = (int)fd, .events = POLLPRI};
	int r = poll(&p, 1, (int)ms);
	RETURN_LONG(r >= 0 ? r : -errno);
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_waits_poll_fd, 0, 2, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, fd, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, ms, IS_LONG, 0)
ZEND_END_ARG_INFO()

// System V semaphores and message queues, as sysvsem and sysvmsg call them.

// waits_ipc_new(bool $queue): int
// A message queue, or a semaphore with the value 0, of the process's own.
// Returns its id, or minus the errno.
PHP_FUNCTION(waits_ipc_new)
{
	bool queue;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_BOOL(queue)
	ZEND_PARSE_PARAMETERS_END();
	int id = queue ? msgget(IPC_PRIVATE, 0600) : semget(IPC_PRIVATE, 1, 0600);
	RETURN_LONG(id >= 0 ? id : -errno);
}

// waits_ipc_remove(int $id, bool $queue): void
PHP_FUNCTION(waits_ipc_remove)
{
	zend_long id;
	bool queue;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_LONG(id)
		Z_PARAM_BOOL(queue)
	ZEND_PARSE_PARAMETERS_END();
	if (queue) {
		msgctl((int)id, IPC_RMID, NULL);
	} else {
		semctl((int)id, 0, IPC_RMID);
	}
}

// waits_sem_add(int $id, int $by): int
// Adds $by to the semaphore; a negative $by waits until the value allows
// it. Returns 0, or the errno.
PHP_FUNCTION(waits_sem_add)
{
	zend_long id, by;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_LONG(id)
		Z_PARAM_LONG(by)
	ZEND_PARSE_PARAMETERS_END();
	struct sembuf op = {.sem_op = (short)by};
	RETURN_LONG(semop((int)id, &op, 1) == 0 ? 0 : errno);
}

typedef struct {
	long type;
	char text[1024];
} waits_message;

// waits_msg_send(int $id, int $bytes, bool $wait): int
// Sends a message of $bytes (1024 at most), waiting for room in a queue
// that is full when $wait says so. Returns 0, or the errno.
PHP_FUNCTION(waits_msg_send)
{
	zend_long id, bytes;
	bool wait;
	ZEND_PARSE_PARAMETERS_START(3, 3)
		Z_PARAM_LONG(id)
		Z_PARAM_LONG(bytes)
		Z_PARAM_BOOL(wait)
	ZEND_PARSE_PARAMETERS_END();
	waits_message message = {.type = 1};
	if (bytes < 0 || bytes > (zend_long)sizeof(message.text)) {
		RETURN_LONG(EINVAL);
	}
	RETURN_LONG(msgsnd((int)id, &message, (size_t)bytes, wait ? 0 : IPC_NOWAIT) == 0 ? 0 : errno);
}

// waits_msg_receive(int $id): int
// Waits for a message. Returns its size, or minus the errno.
PHP_FUNCTION(waits_msg_receive)
{
	zend_long id;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(id)
	ZEND_PARSE_PARAMETERS_END();
	waits_message message;
	ssize_t n = msgrcv((int)id, &message, sizeof(message.text), 0, 0);
	RETURN_LONG(n >= 0 ? n : -errno);
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_waits_ipc_new, 0, 1, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, queue, _IS_BOOL, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_waits_ipc_remove, 0, 2, IS_VOID, 0)
	ZEND_ARG_TYPE_INFO(0, id, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, queue, _IS_BOOL, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_waits_sem_add, 0, 2, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, id, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, by, IS_LONG, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_waits_msg_send, 0, 3, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, id, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, bytes, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, wait, _IS_BOOL, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_waits_msg_receive, 0, 1, IS_LONG, 0)
	ZEND_ARG_TYPE_INFO(0, id, IS_LONG, 0)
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

// Says goodbye on fd, waits for the server's answer and closes fd.
static void goodbye(int fd)
{
	char answer[16];
	if (send(fd, "bye\n", 4, MSG_NOSIGNAL) == 4) {
		(void)!recv(fd, answer, sizeof(answer), 0);
	}
	close(fd);
}

static void farewell_free(zend_object *obj)
{
	farewell *f = (farewell *)((char *)obj - offsetof(farewell, std));
	if (f->fd >= 0) {
		goodbye(f->fd);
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

// WaitsFarewell::fd(): int. The connection's descriptor.
PHP_METHOD(WaitsFarewell, fd)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_LONG(((farewell *)((char *)Z_OBJ_P(ZEND_THIS) - offsetof(farewell, std)))->fd);
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_farewell_fd, 0, 0, IS_LONG, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry farewell_methods[] = {
	PHP_ME(WaitsFarewell, __construct, arginfo_farewell_construct, ZEND_ACC_PUBLIC)
	PHP_ME(WaitsFarewell, fd, arginfo_farewell_fd, ZEND_ACC_PUBLIC)
	PHP_FE_END
};

// class WaitsLink: a connection that several objects share, as a database
// connection and its statements do, or a broker's connection and its
// channels. ask() sends a line and waits for the line that answers it.
// class WaitsPart is such an object: made by WaitsLink::part() or from a
// link (new WaitsPart($link)), it asks on the link's connection.
typedef struct {
	int fd;
	zend_object *link;   // of a part: the link it keeps
	zend_object std;
} shared;

static zend_object_handlers link_handlers;
static zend_class_entry *link_ce, *part_ce;

static shared *link_of(zend_object *obj)
{
	return (shared *)((char *)obj - offsetof(shared, std));
}

static void link_free(zend_object *obj)
{
	shared *l = link_of(obj);
	if (l->link != NULL) {
		OBJ_RELEASE(l->link);
	} else if (l->fd >= 0) {
		close(l->fd);
	}
	zend_object_std_dtor(obj);
}

static zend_object *link_new(zend_class_entry *ce)
{
	shared *l = zend_object_alloc(sizeof(*l), ce);
	l->fd = -1;
	zend_object_std_init(&l->std, ce);
	object_properties_init(&l->std, ce);
	l->std.handlers = &link_handlers;
	return &l->std;
}

// Makes part ask on the connection of from.
static void part_of(zend_object *part, zend_object *from)
{
	shared *p = link_of(part);
	p->fd = link_of(from)->fd;
	p->link = from;
	GC_ADDREF(from);
}

// WaitsLink::__construct(string $ip, int $port)
PHP_METHOD(WaitsLink, __construct)
{
	char *ip;
	size_t ip_len;
	zend_long port;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_STRING(ip, ip_len)
		Z_PARAM_LONG(port)
	ZEND_PARSE_PARAMETERS_END();
	shared *l = link_of(Z_OBJ_P(ZEND_THIS));
	int fd = l->fd >= 0 ? -1 : connected(ip, port);
	if (fd < 0) {
		zend_throw_exception(NULL, "WaitsLink: no connection, or connected already", 0);
		RETURN_THROWS();
	}
	l->fd = fd;
}

// WaitsLink::part(): WaitsPart
PHP_METHOD(WaitsLink, part)
{
	ZEND_PARSE_PARAMETERS_NONE();
	object_init_ex(return_value, part_ce);
	part_of(Z_OBJ_P(return_value), Z_OBJ_P(ZEND_THIS));
}

// WaitsPart::__construct(WaitsLink $link)
PHP_METHOD(WaitsPart, __construct)
{
	zval *from;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_OBJECT_OF_CLASS(from, link_ce)
	ZEND_PARSE_PARAMETERS_END();
	if (link_of(Z_OBJ_P(ZEND_THIS))->link != NULL) {
		zend_throw_exception(NULL, "WaitsPart: made already", 0);
		RETURN_THROWS();
	}
	part_of(Z_OBJ_P(ZEND_THIS), Z_OBJ_P(from));
}

// WaitsLink::ask(string $line): string|false, and WaitsPart::ask()
// Sends $line and waits for the line that comes back, as a library does
// for the answer to its question: in recv() on the connection.
PHP_METHOD(WaitsLink, ask)
{
	zend_string *line;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(line)
	ZEND_PARSE_PARAMETERS_END();
	int fd = link_of(Z_OBJ_P(ZEND_THIS))->fd;
	char answer[128];
	size_t n = 0;
	if (fd < 0 || send(fd, ZSTR_VAL(line), ZSTR_LEN(line), MSG_NOSIGNAL) != (ssize_t)ZSTR_LEN(line)
		|| send(fd, "\n", 1, MSG_NOSIGNAL) != 1) {
		RETURN_FALSE;
	}
	for (;;) {
		if (n == sizeof(answer) || recv(fd, answer + n, 1, 0) != 1) {
			RETURN_FALSE;
		}
		if (answer[n] == '\n') {
			RETURN_STRINGL(answer, n);
		}
		n++;
	}
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_link_construct, 0, 0, 2)
	ZEND_ARG_TYPE_INFO(0, ip, IS_STRING, 0)
	ZEND_ARG_TYPE_INFO(0, port, IS_LONG, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_link_part, 0, 0, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_link_ask, 0, 0, 1)
	ZEND_ARG_TYPE_INFO(0, line, IS_STRING, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_part_construct, 0, 0, 1)
	ZEND_ARG_INFO(0, link)
ZEND_END_ARG_INFO()

static const zend_function_entry link_methods[] = {
	PHP_ME(WaitsLink, __construct, arginfo_link_construct, ZEND_ACC_PUBLIC)
	PHP_ME(WaitsLink, part, arginfo_link_part, ZEND_ACC_PUBLIC)
	PHP_ME(WaitsLink, ask, arginfo_link_ask, ZEND_ACC_PUBLIC)
	PHP_FE_END
};

static const zend_function_entry part_methods[] = {
	PHP_ME(WaitsPart, __construct, arginfo_part_construct, ZEND_ACC_PUBLIC)
	ZEND_MALIAS(WaitsLink, ask, ask, arginfo_link_ask, ZEND_ACC_PUBLIC)
	PHP_FE_END
};

// PDO driver "waits" (DSN "waits:<ip>:<port>"): a connection says goodbye
// when it goes, as PDO ODBC's do, and so does each statement of it, as SQL
// Server's do. The classes of both are PDO's, and no function of PDO runs
// when their last reference goes.
static int pdo_waits_stmt_dtor(pdo_stmt_t *stmt)
{
	goodbye((int)(intptr_t)stmt->driver_data);
	return 1;
}

static const struct pdo_stmt_methods pdo_waits_stmt_methods = {.dtor = pdo_waits_stmt_dtor};

// The statement speaks on a descriptor of its own for the connection:
// at request shutdown a connection may go before its statements.
static bool pdo_waits_prepare(pdo_dbh_t *dbh, zend_string *sql, pdo_stmt_t *stmt, zval *options)
{
	int fd = dup((int)(intptr_t)dbh->driver_data);
	if (fd < 0) {
		return false;
	}
	stmt->driver_data = (void *)(intptr_t)fd;
	stmt->methods = &pdo_waits_stmt_methods;
	return true;
}

static void pdo_waits_close(pdo_dbh_t *dbh)
{
	goodbye((int)(intptr_t)dbh->driver_data);
}

static const struct pdo_dbh_methods pdo_waits_methods = {.closer = pdo_waits_close, .preparer = pdo_waits_prepare};

// PDO throws when this fails.
static int pdo_waits_connect(pdo_dbh_t *dbh, zval *options)
{
	char ip[64];
	const char *colon = strchr(dbh->data_source, ':');
	if (colon == NULL || (size_t)(colon - dbh->data_source) >= sizeof(ip)) {
		return 0;
	}
	snprintf(ip, sizeof(ip), "%.*s", (int)(colon - dbh->data_source), dbh->data_source);
	int fd = connected(ip, ZEND_STRTOL(colon + 1, NULL, 10));
	if (fd < 0) {
		return 0;
	}
	dbh->driver_data = (void *)(intptr_t)fd;
	dbh->methods = &pdo_waits_methods;
	return 1;
}

static const pdo_driver_t pdo_waits_driver = {PDO_DRIVER_HEADER(waits), pdo_waits_connect};

static PHP_MINIT_FUNCTION(waits)
{
	zend_class_entry ce;
	INIT_CLASS_ENTRY(ce, "WaitsFarewell", farewell_methods);
	zend_register_internal_class(&ce)->create_object = farewell_new;
	memcpy(&farewell_handlers, &std_object_handlers, sizeof(farewell_handlers));
	farewell_handlers.offset = offsetof(farewell, std);
	farewell_handlers.free_obj = farewell_free;
	farewell_handlers.clone_obj = NULL;
	INIT_CLASS_ENTRY(ce, "WaitsLink", link_methods);
	link_ce = zend_register_internal_class(&ce);
	INIT_CLASS_ENTRY(ce, "WaitsPart", part_methods);
	part_ce = zend_register_internal_class(&ce);
	link_ce->create_object = part_ce->create_object = link_new;
	memcpy(&link_handlers, &std_object_handlers, sizeof(link_handlers));
	link_handlers.offset = offsetof(shared, std);
	link_handlers.free_obj = link_free;
	link_handlers.clone_obj = NULL;
#if PHP_VERSION_ID >= 80400
	// What PDO::connect() makes for the driver: a class of this extension
	// that makes its objects as PDO does.
	INIT_NS_CLASS_ENTRY(ce, "Pdo", "Waits", NULL);
	if (php_pdo_register_driver_specific_ce(&pdo_waits_driver, zend_register_internal_class_ex(&ce, php_pdo_get_dbh_ce())) != SUCCESS) {
		return FAILURE;
	}
#endif
	return php_pdo_register_driver(&pdo_waits_driver);
}

static PHP_MSHUTDOWN_FUNCTION(waits)
{
	php_pdo_unregister_driver(&pdo_waits_driver);
	return SUCCESS;
}

static const zend_function_entry waits_functions[] = {
	PHP_FE(waits_record_lock, arginfo_waits_record_lock)
	PHP_FE(waits_epoll, arginfo_waits_epoll)
	PHP_FE(waits_line, arginfo_waits_line)
	PHP_FE(waits_poll, arginfo_waits_poll)
	PHP_FE(waits_poll_fd, arginfo_waits_poll_fd)
	PHP_FE(waits_open, arginfo_waits_open)
	PHP_FE(waits_ipc_new, arginfo_waits_ipc_new)
	PHP_FE(waits_ipc_remove, arginfo_waits_ipc_remove)
	PHP_FE(waits_sem_add, arginfo_waits_sem_add)
	PHP_FE(waits_msg_send, arginfo_waits_msg_send)
	PHP_FE(waits_msg_receive, arginfo_waits_msg_receive)
	PHP_FE_END
};

static const zend_module_dep waits_deps[] = {
	ZEND_MOD_REQUIRED("pdo")
	ZEND_MOD_END
};

zend_module_entry waits_module_entry = {
	STANDARD_MODULE_HEADER_EX, NULL,
	waits_deps,
	"waits",
	waits_functions,
	PHP_MINIT(waits), PHP_MSHUTDOWN(waits), NULL, NULL, NULL,
	"1",
	STANDARD_MODULE_PROPERTIES
};

ZEND_GET_MODULE(waits)
