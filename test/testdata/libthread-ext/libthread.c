// A PHP extension for the tests of a library's own thread: each library
// function that the cairo binary defines over the system's, called on a
// thread that the extension starts for the call and PHP knows nothing of,
// as a library that sends, logs or resolves in the background calls them.
//
// A function is looked up by its name in the process (dlsym), which is what
// the dynamic linker binds a library's own call to: the binary's definition
// where it has one, and the system's otherwise. So a group names exactly
// the functions it calls, and library_thread_test.go holds those names
// against the functions the binary defines.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <arpa/inet.h>
#include <arpa/nameser.h>
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <netdb.h>
#include <netinet/in.h>
#include <poll.h>
#include <pthread.h>
#include <resolv.h>
#include <stdint.h>
#include <stdio.h>
#include <string.h>
#include <sys/epoll.h>
#include <sys/file.h>
#include <sys/ipc.h>
#include <sys/mman.h>
#include <sys/msg.h>
#include <sys/select.h>
#include <sys/sem.h>
#include <sys/socket.h>
#include <sys/stat.h>
#include <sys/syscall.h>
#include <sys/uio.h>
#include <sys/wait.h>
#include <time.h>
#include <unistd.h>

#include <php.h>

// A group's result where the process has no function of a name it calls.
#define ABSENT (-1000)

// How long a call waits for what never comes.
#define WAIT_MS 30
#define WAIT_NS (WAIT_MS * 1000000L)

// CALL(result, name, parameters...) declares name_ as the process's function
// of that name, and ends the group where the process has none.
#define CALL(result, name, ...) \
	result (*name##_)(__VA_ARGS__) = (result (*)(__VA_ARGS__))dlsym(RTLD_DEFAULT, #name); \
	if (name##_ == NULL) { \
		return ABSENT; \
	}

// A socket that nothing is ever sent to, whose reads give up after WAIT_MS,
// and one that takes what is written to it: the process's, made once.
static int idle = -1;
static int sink = -1;
static pthread_once_t made = PTHREAD_ONCE_INIT;

static void fixtures(void)
{
	int quiet[2], fed[2];
	struct timeval wait = {0, WAIT_MS * 1000};
	if (socketpair(AF_UNIX, SOCK_STREAM, 0, quiet) != 0 || socketpair(AF_UNIX, SOCK_STREAM, 0, fed) != 0) {
		return;
	}
	if (setsockopt(quiet[0], SOL_SOCKET, SO_RCVTIMEO, &wait, sizeof(wait)) != 0) {
		return;
	}
	sink = fed[0];
	idle = quiet[0];
}

// What a call returned, or its errno with a minus sign where it failed.
static long told(long rc)
{
	return rc < 0 ? -(long)errno : rc;
}

static long g_poll(void)
{
	CALL(int, poll, struct pollfd *, nfds_t, int)
	struct pollfd p = {idle, POLLIN, 0};
	return told(poll_(&p, 1, WAIT_MS));
}

static long g_poll_chk(void)
{
	CALL(int, __poll_chk, struct pollfd *, nfds_t, int, size_t)
	struct pollfd p = {idle, POLLIN, 0};
	return told(__poll_chk_(&p, 1, WAIT_MS, sizeof(p)));
}

static long g_ppoll(void)
{
	CALL(int, ppoll, struct pollfd *, nfds_t, const struct timespec *, const sigset_t *)
	struct pollfd p = {idle, POLLIN, 0};
	struct timespec wait = {0, WAIT_NS};
	return told(ppoll_(&p, 1, &wait, NULL));
}

static long g_ppoll_chk(void)
{
	CALL(int, __ppoll_chk, struct pollfd *, nfds_t, const struct timespec *, const sigset_t *, size_t)
	struct pollfd p = {idle, POLLIN, 0};
	struct timespec wait = {0, WAIT_NS};
	return told(__ppoll_chk_(&p, 1, &wait, NULL, sizeof(p)));
}

static long g_select(void)
{
	CALL(int, select, int, fd_set *, fd_set *, fd_set *, struct timeval *)
	fd_set r;
	FD_ZERO(&r);
	FD_SET(idle, &r);
	struct timeval wait = {0, WAIT_MS * 1000};
	return told(select_(idle + 1, &r, NULL, NULL, &wait));
}

static long g_pselect(void)
{
	CALL(int, pselect, int, fd_set *, fd_set *, fd_set *, const struct timespec *, const sigset_t *)
	fd_set r;
	FD_ZERO(&r);
	FD_SET(idle, &r);
	struct timespec wait = {0, WAIT_NS};
	return told(pselect_(idle + 1, &r, NULL, NULL, &wait, NULL));
}

static long g_read(void)
{
	CALL(ssize_t, read, int, void *, size_t)
	char b[8];
	return told(read_(idle, b, sizeof(b)));
}

static long g_read_chk(void)
{
	CALL(ssize_t, __read_chk, int, void *, size_t, size_t)
	char b[8];
	return told(__read_chk_(idle, b, sizeof(b), sizeof(b)));
}

static long g_readv(void)
{
	CALL(ssize_t, readv, int, const struct iovec *, int)
	char b[8];
	struct iovec v = {b, sizeof(b)};
	return told(readv_(idle, &v, 1));
}

static long g_recv(void)
{
	CALL(ssize_t, recv, int, void *, size_t, int)
	char b[8];
	return told(recv_(idle, b, sizeof(b), 0));
}

static long g_recv_chk(void)
{
	CALL(ssize_t, __recv_chk, int, void *, size_t, size_t, int)
	char b[8];
	return told(__recv_chk_(idle, b, sizeof(b), sizeof(b), 0));
}

static long g_recvfrom(void)
{
	CALL(ssize_t, recvfrom, int, void *, size_t, int, struct sockaddr *, socklen_t *)
	char b[8];
	return told(recvfrom_(idle, b, sizeof(b), 0, NULL, NULL));
}

static long g_recvfrom_chk(void)
{
	CALL(ssize_t, __recvfrom_chk, int, void *, size_t, size_t, int, struct sockaddr *, socklen_t *)
	char b[8];
	return told(__recvfrom_chk_(idle, b, sizeof(b), sizeof(b), 0, NULL, NULL));
}

static long g_recvmsg(void)
{
	CALL(ssize_t, recvmsg, int, struct msghdr *, int)
	char b[8];
	struct iovec v = {b, sizeof(b)};
	struct msghdr m = {.msg_iov = &v, .msg_iovlen = 1};
	return told(recvmsg_(idle, &m, 0));
}

static long g_write(void)
{
	CALL(ssize_t, write, int, const void *, size_t)
	return told(write_(sink, "x", 1));
}

static long g_writev(void)
{
	CALL(ssize_t, writev, int, const struct iovec *, int)
	struct iovec v = {"x", 1};
	return told(writev_(sink, &v, 1));
}

static long g_send(void)
{
	CALL(ssize_t, send, int, const void *, size_t, int)
	return told(send_(sink, "x", 1, 0));
}

static long g_sendto(void)
{
	CALL(ssize_t, sendto, int, const void *, size_t, int, const struct sockaddr *, socklen_t)
	return told(sendto_(sink, "x", 1, 0, NULL, 0));
}

static long g_sendmsg(void)
{
	CALL(ssize_t, sendmsg, int, const struct msghdr *, int)
	struct iovec v = {"x", 1};
	struct msghdr m = {.msg_iov = &v, .msg_iovlen = 1};
	return told(sendmsg_(sink, &m, 0));
}

// A TCP socket bound to a port of this machine that the system chose, with
// its address in *at. Nothing listens there until the caller says so.
static int bound(struct sockaddr_in *at)
{
	socklen_t len = sizeof(*at);
	int fd = socket(AF_INET, SOCK_STREAM, 0);
	memset(at, 0, sizeof(*at));
	at->sin_family = AF_INET;
	at->sin_addr.s_addr = htonl(INADDR_LOOPBACK);
	if (fd < 0 || bind(fd, (struct sockaddr *)at, sizeof(*at)) != 0 || getsockname(fd, (struct sockaddr *)at, &len) != 0) {
		return -1;
	}
	return fd;
}

// A connect to a port that nothing listens on, which the system refuses.
static long g_connect(void)
{
	CALL(int, connect, int, const struct sockaddr *, socklen_t)
	struct sockaddr_in at;
	int taken = bound(&at);
	int fd = socket(AF_INET, SOCK_STREAM, 0);
	long rc = told(connect_(fd, (struct sockaddr *)&at, sizeof(at)));
	close(fd);
	close(taken);
	return rc;
}

// A listener whose accept gives up after WAIT_MS.
static int listener(void)
{
	struct sockaddr_in at;
	struct timeval wait = {0, WAIT_MS * 1000};
	int fd = bound(&at);
	listen(fd, 1);
	setsockopt(fd, SOL_SOCKET, SO_RCVTIMEO, &wait, sizeof(wait));
	return fd;
}

static long g_accept(void)
{
	CALL(int, accept, int, struct sockaddr *, socklen_t *)
	int fd = listener();
	long rc = told(accept_(fd, NULL, NULL));
	close(fd);
	return rc;
}

static long g_accept4(void)
{
	CALL(int, accept4, int, struct sockaddr *, socklen_t *, int)
	int fd = listener();
	long rc = told(accept4_(fd, NULL, NULL, 0));
	close(fd);
	return rc;
}

static long g_close(void)
{
	CALL(int, close, int)
	return told(close_(dup(idle)));
}

static long g_dup2(void)
{
	CALL(int, dup2, int, int)
	int fd = dup(idle);
	long rc = dup2_(idle, fd) == fd ? 0 : -(long)errno;
	close(fd);
	return rc;
}

static long g_dup3(void)
{
	CALL(int, dup3, int, int, int)
	int fd = dup(idle);
	long rc = dup3_(idle, fd, O_CLOEXEC) == fd ? 0 : -(long)errno;
	close(fd);
	return rc;
}

static long g_socketpair(void)
{
	CALL(int, socketpair, int, int, int, int *)
	int pair[2];
	long rc = told(socketpair_(AF_UNIX, SOCK_STREAM, 0, pair));
	if (rc == 0) {
		close(pair[0]);
		close(pair[1]);
	}
	return rc;
}

static long g_fstat(void)
{
	CALL(int, fstat, int, struct stat *)
	struct stat st;
	return told(fstat_(idle, &st));
}

// The flags of a descriptor, and a record lock on a file that nobody else
// has, which is the call that waits.
static long locked(int (*fcntl_)(int, int, ...))
{
	FILE *f = tmpfile();
	struct flock whole = {.l_type = F_WRLCK, .l_whence = SEEK_SET};
	if (f == NULL) {
		return -(long)errno;
	}
	long rc = fcntl_(idle, F_GETFD) < 0 ? -(long)errno : told(fcntl_(fileno(f), F_SETLKW, &whole));
	fclose(f);
	return rc;
}

// Three bytes from one pipe to another.
static long g_splice(void)
{
	CALL(ssize_t, splice, int, off_t *, int, off_t *, size_t, unsigned)
	int from[2], to[2];
	if (pipe(from) != 0) {
		return told(-1);
	}
	if (pipe(to) != 0 || syscall(SYS_write, from[1], "abc", 3) != 3) {
		return told(-1);
	}
	long r = told(splice_(from[0], NULL, to[1], NULL, 8, 0));
	for (int i = 0; i < 2; i++) {
		syscall(SYS_close, from[i]);
		syscall(SYS_close, to[i]);
	}
	return r;
}

static long g_sendfile(void)
{
	CALL(ssize_t, sendfile, int, int, off_t *, size_t)
	int file = (int)syscall(SYS_openat, AT_FDCWD, "/proc/self/exe", O_RDONLY | O_CLOEXEC, 0);
	if (file < 0) {
		return told(-1);
	}
	long r = told(sendfile_(sink, file, NULL, 4));
	syscall(SYS_close, file);
	return r;
}

static long g_fcntl(void)
{
	CALL(int, fcntl, int, int, ...)
	return locked(fcntl_);
}

static long g_fcntl64(void)
{
	CALL(int, fcntl64, int, int, ...)
	return locked(fcntl64_);
}

// A call on a file of this process alone.
static long on_file(int (*call)(int))
{
	FILE *f = tmpfile();
	if (f == NULL) {
		return -(long)errno;
	}
	long rc = told(call(fileno(f)));
	fclose(f);
	return rc;
}

// The function a group found, for the call that on_file() makes of it: the
// group's own thread's.
static __thread int (*flock_)(int, int);
static int flock_whole(int fd) { return flock_(fd, LOCK_EX); }

static long g_flock(void)
{
	flock_ = (int (*)(int, int))dlsym(RTLD_DEFAULT, "flock");
	return flock_ == NULL ? ABSENT : on_file(flock_whole);
}

static __thread int (*lockf_)(int, int, off_t);
static int lockf_whole(int fd) { return lockf_(fd, F_LOCK, 0); }

static long g_lockf(void)
{
	lockf_ = (int (*)(int, int, off_t))dlsym(RTLD_DEFAULT, "lockf");
	return lockf_ == NULL ? ABSENT : on_file(lockf_whole);
}

static long g_lockf64(void)
{
	lockf_ = (int (*)(int, int, off_t))dlsym(RTLD_DEFAULT, "lockf64");
	return lockf_ == NULL ? ABSENT : on_file(lockf_whole);
}

static long g_fsync(void)
{
	CALL(int, fsync, int)
	return on_file(fsync_);
}

static long g_fdatasync(void)
{
	CALL(int, fdatasync, int)
	return on_file(fdatasync_);
}

static long g_epoll_wait(void)
{
	CALL(int, epoll_wait, int, struct epoll_event *, int, int)
	struct epoll_event ev;
	int e = epoll_create1(0);
	long rc = told(epoll_wait_(e, &ev, 1, WAIT_MS));
	close(e);
	return rc;
}

static long g_epoll_pwait(void)
{
	CALL(int, epoll_pwait, int, struct epoll_event *, int, int, const sigset_t *)
	struct epoll_event ev;
	int e = epoll_create1(0);
	long rc = told(epoll_pwait_(e, &ev, 1, WAIT_MS, NULL));
	close(e);
	return rc;
}

static long g_sleep(void)
{
	CALL(unsigned int, sleep, unsigned int)
	return (long)sleep_(0);
}

static long g_usleep(void)
{
	CALL(int, usleep, useconds_t)
	return told(usleep_(WAIT_MS * 1000));
}

static long g_nanosleep(void)
{
	CALL(int, nanosleep, const struct timespec *, struct timespec *)
	struct timespec wait = {0, WAIT_NS};
	return told(nanosleep_(&wait, NULL));
}

// clock_nanosleep() returns its error and sets no errno.
static long g_clock_nanosleep(void)
{
	CALL(int, clock_nanosleep, clockid_t, int, const struct timespec *, struct timespec *)
	struct timespec wait = {0, WAIT_NS};
	return -(long)clock_nanosleep_(CLOCK_MONOTONIC, 0, &wait, NULL);
}

// A child of this thread that ends with the status 7 after WAIT_MS. It
// makes its system calls directly: the copy of a process with many threads
// can call nothing that takes a lock.
static pid_t child(void)
{
	pid_t pid = fork();
	if (pid == 0) {
		struct timespec wait = {0, WAIT_NS};
		syscall(SYS_clock_nanosleep, CLOCK_MONOTONIC, 0, &wait, NULL);
		syscall(SYS_exit_group, 7);
	}
	return pid;
}

// The status the child ended with, as its wait told it.
static long ended(pid_t pid, pid_t waited, int status)
{
	if (waited != pid) {
		return -(long)errno;
	}
	return WIFEXITED(status) ? WEXITSTATUS(status) : -1;
}

static long g_waitpid(void)
{
	CALL(pid_t, waitpid, pid_t, int *, int)
	int status = 0;
	pid_t pid = child();
	if (pid < 0) {
		return -(long)errno;
	}
	pid_t waited = waitpid_(pid, &status, 0);
	return ended(pid, waited, status);
}

static long g_wait4(void)
{
	CALL(pid_t, wait4, pid_t, int *, int, struct rusage *)
	int status = 0;
	pid_t pid = child();
	if (pid < 0) {
		return -(long)errno;
	}
	pid_t waited = wait4_(pid, &status, 0, NULL);
	return ended(pid, waited, status);
}

static long g_popen(void)
{
	CALL(FILE *, popen, const char *, const char *)
	CALL(int, pclose, FILE *)
	FILE *p = popen_("exit 3", "r");
	if (p == NULL) {
		return -(long)errno;
	}
	int status = pclose_(p);
	return WIFEXITED(status) ? WEXITSTATUS(status) : -1;
}

static long g_mmap(void)
{
	CALL(void *, mmap, void *, size_t, int, int, int, off_t)
	void *m = mmap_(NULL, 4096, PROT_READ, MAP_PRIVATE | MAP_ANONYMOUS, -1, 0);
	if (m == MAP_FAILED) {
		return -(long)errno;
	}
	munmap(m, 4096);
	return 0;
}

static long g_dlopen(void)
{
	CALL(void *, dlopen, const char *, int)
	void *program = dlopen_(NULL, RTLD_NOW);
	if (program == NULL) {
		return -1;
	}
	dlclose(program);
	return 0;
}

static long g_semop(void)
{
	CALL(int, semop, int, struct sembuf *, size_t)
	struct sembuf up = {0, 1, 0};
	int id = semget(IPC_PRIVATE, 1, 0600);
	if (id < 0) {
		return -(long)errno;
	}
	long rc = told(semop_(id, &up, 1));
	semctl(id, 0, IPC_RMID);
	return rc;
}

static long g_msg(void)
{
	CALL(int, msgsnd, int, const void *, size_t, int)
	CALL(ssize_t, msgrcv, int, void *, size_t, long, int)
	struct { long type; char text[4]; } m = {1, "abc"};
	int id = msgget(IPC_PRIVATE, 0600);
	if (id < 0) {
		return -(long)errno;
	}
	long rc = told(msgsnd_(id, &m, sizeof(m.text), 0));
	if (rc == 0) {
		rc = told(msgrcv_(id, &m, sizeof(m.text), 1, 0));
	}
	msgctl(id, IPC_RMID, NULL);
	return rc;
}

static long g_getnameinfo(void)
{
	CALL(int, getnameinfo, const struct sockaddr *, socklen_t, char *, socklen_t, char *, socklen_t, int)
	struct sockaddr_in a = {.sin_family = AF_INET, .sin_port = htons(80)};
	char host[64], serv[16];
	a.sin_addr.s_addr = htonl(INADDR_LOOPBACK);
	return getnameinfo_((struct sockaddr *)&a, sizeof(a), host, sizeof(host), serv, sizeof(serv), NI_NUMERICHOST | NI_NUMERICSERV);
}

// The resolver's question, put to a name server of its own: a port of this
// machine that nothing listens on, so the question is refused at once and no
// answer depends on the machine's servers.
static long g_res_nsearch(void)
{
#ifdef __GLIBC__
	CALL(int, res_nsearch, res_state, const char *, int, int, unsigned char *, int)
	struct __res_state st;
	unsigned char answer[512];
	memset(&st, 0, sizeof(st));
	if (res_ninit(&st) != 0) {
		return -2;
	}
	int taken = bound(&st.nsaddr_list[0]);
	st.nscount = 1;
	st.retrans = 1;
	st.retry = 1;
	st.options &= ~(unsigned long)(RES_DNSRCH | RES_DEFNAMES);
	int rc = res_nsearch_(&st, "libthread.test.", C_IN, T_A, answer, sizeof(answer));
	res_nclose(&st);
	close(taken);
	return rc < 0 ? -1 : rc;
#else
	return ABSENT;
#endif
}

// curl's options by their numbers: the extension is built without curl's
// headers, and runs where the process has no curl.
enum { URL = 10002, PROXY = 10004, TIMEOUT_MS = 155 };

// A transfer to a port that nothing listens on: curl's "could not connect".
static long g_curl_easy(void)
{
	CALL(void *, curl_easy_init, void)
	CALL(int, curl_easy_setopt, void *, int, ...)
	CALL(int, curl_easy_perform, void *)
	CALL(void, curl_easy_cleanup, void *)
	struct sockaddr_in at;
	char url[64];
	int taken = bound(&at);
	void *easy = curl_easy_init_();
	if (easy == NULL) {
		close(taken);
		return -1;
	}
	snprintf(url, sizeof(url), "http://127.0.0.1:%d/", (int)ntohs(at.sin_port));
	curl_easy_setopt_(easy, URL, url);
	curl_easy_setopt_(easy, PROXY, "");
	curl_easy_setopt_(easy, TIMEOUT_MS, 5000L);
	long rc = curl_easy_perform_(easy);
	curl_easy_cleanup_(easy);
	close(taken);
	return rc;
}

static long g_curl_multi(void)
{
	CALL(void *, curl_multi_init, void)
	CALL(int, curl_multi_wait, void *, void *, unsigned int, int, int *)
	CALL(int, curl_multi_cleanup, void *)
	int ready = 0;
	void *multi = curl_multi_init_();
	if (multi == NULL) {
		return -1;
	}
	long rc = curl_multi_wait_(multi, NULL, 0, WAIT_MS, &ready);
	curl_multi_cleanup_(multi);
	return rc;
}

// libpq with no connection: each call says so and does nothing.
static long g_pq(void)
{
	CALL(void *, PQexecParams, void *, const char *, int, const void *, const char *const *, const int *, const int *, int)
	CALL(void, PQreset, void *)
	CALL(void, PQfinish, void *)
	long rc = PQexecParams_(NULL, "select 1", 0, NULL, NULL, NULL, NULL, 0) == NULL ? 0 : -1;
	PQreset_(NULL);
	PQfinish_(NULL);
	return rc;
}

// Ends the process with the status 42.
static long g_exit(void)
{
	CALL(void, _exit, int)
	_exit_(42);
	return -1;
}

static const struct {
	const char *names;   // the functions the group calls by name, with ", " between two
	long (*call)(void);
} groups[] = {
	{"poll", g_poll}, {"__poll_chk", g_poll_chk}, {"ppoll", g_ppoll}, {"__ppoll_chk", g_ppoll_chk},
	{"select", g_select}, {"pselect", g_pselect},
	{"read", g_read}, {"__read_chk", g_read_chk}, {"readv", g_readv},
	{"recv", g_recv}, {"__recv_chk", g_recv_chk}, {"recvfrom", g_recvfrom}, {"__recvfrom_chk", g_recvfrom_chk},
	{"recvmsg", g_recvmsg},
	{"write", g_write}, {"writev", g_writev}, {"send", g_send}, {"sendto", g_sendto}, {"sendmsg", g_sendmsg},
	{"connect", g_connect}, {"accept", g_accept}, {"accept4", g_accept4},
	{"close", g_close}, {"dup2", g_dup2}, {"dup3", g_dup3}, {"fstat", g_fstat}, {"socketpair", g_socketpair},
	{"splice", g_splice}, {"sendfile", g_sendfile},
	{"fcntl", g_fcntl}, {"fcntl64", g_fcntl64},
	{"flock", g_flock}, {"lockf", g_lockf}, {"lockf64", g_lockf64},
	{"fsync", g_fsync}, {"fdatasync", g_fdatasync},
	{"epoll_wait", g_epoll_wait}, {"epoll_pwait", g_epoll_pwait},
	{"sleep", g_sleep}, {"usleep", g_usleep}, {"nanosleep", g_nanosleep}, {"clock_nanosleep", g_clock_nanosleep},
	{"waitpid", g_waitpid}, {"wait4", g_wait4}, {"popen, pclose", g_popen},
	{"mmap", g_mmap}, {"dlopen", g_dlopen},
	{"semop", g_semop}, {"msgsnd, msgrcv", g_msg},
	{"getnameinfo", g_getnameinfo}, {"res_nsearch", g_res_nsearch},
	{"curl_easy_perform, curl_easy_cleanup", g_curl_easy}, {"curl_multi_wait", g_curl_multi},
	{"PQexecParams, PQreset, PQfinish", g_pq},
	{"_exit", g_exit},
};
#define GROUPS (sizeof(groups) / sizeof(groups[0]))

static void *on_thread(void *group)
{
	return (void *)(intptr_t)groups[(uintptr_t)group].call();
}

// libthread_names(): list<string>
// The names of each group's functions, by the group's number.
PHP_FUNCTION(libthread_names)
{
	ZEND_PARSE_PARAMETERS_NONE();
	array_init_size(return_value, GROUPS);
	for (size_t i = 0; i < GROUPS; i++) {
		add_next_index_string(return_value, groups[i].names);
	}
}

// libthread_call(int $group): ?int
// Makes the group's calls on a thread of its own and waits for it. Returns
// what the group tells: 0 or a count, an errno with a minus sign, or -1000
// where the process lacks a function. Null: no such group, or no thread.
PHP_FUNCTION(libthread_call)
{
	zend_long group;
	pthread_t thread;
	void *result = NULL;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(group)
	ZEND_PARSE_PARAMETERS_END();
	pthread_once(&made, fixtures);
	if (group < 0 || (size_t)group >= GROUPS || idle < 0) {
		RETURN_NULL();
	}
	if (pthread_create(&thread, NULL, on_thread, (void *)(uintptr_t)group) != 0) {
		RETURN_NULL();
	}
	pthread_join(thread, &result);
	RETURN_LONG((zend_long)(intptr_t)result);
}

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_libthread_names, 0, 0, IS_ARRAY, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_WITH_RETURN_TYPE_INFO_EX(arginfo_libthread_call, 0, 1, IS_LONG, 1)
	ZEND_ARG_TYPE_INFO(0, group, IS_LONG, 0)
ZEND_END_ARG_INFO()

static const zend_function_entry libthread_functions[] = {
	PHP_FE(libthread_names, arginfo_libthread_names)
	PHP_FE(libthread_call, arginfo_libthread_call)
	PHP_FE_END
};

zend_module_entry libthread_module_entry = {
	STANDARD_MODULE_HEADER,
	"libthread",
	libthread_functions,
	NULL, NULL, NULL, NULL, NULL,
	"1",
	STANDARD_MODULE_PROPERTIES
};

ZEND_GET_MODULE(libthread)
