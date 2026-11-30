// The waits inside libc, on a thread of Go's.
//
// Some of libc's calls wait in code of libc's own, where nothing of the
// binary's is called: the resolver's question for a DNS record
// (dns_get_record(), checkdnsrr(), getmxrr()), the name of an address
// (gethostbyaddr()), and pclose(), which waits for the child (mail(), a
// popen() that is closed). The binary defines those calls: a listed one
// parks its fiber while a goroutine makes libc's own call on its thread
// (libcwait.go), with a copy of what the call reads and memory of its own
// for what it writes, because a fiber whose context ends goes on and takes
// its buffers with it. libc's resolver stays the resolver: its
// configuration, its search list, every record type.
//
// libc's own call is the next definition after the executable's where
// glibc is shared. The static binary is linked with --wrap for each of
// them (scripts/build-static.sh): its calls come to __wrap_<name>, and
// __real_<name> is libc's.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <arpa/nameser.h>
#include <dlfcn.h>
#include <errno.h>
#include <fcntl.h>
#include <netdb.h>
#include <resolv.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>
#include <unistd.h>

#include <php.h>

#include "_cgo_export.h"
#include "nonblock.h"
#include "nonblock_libc.h"

#define NAME2(name) #name
#define NAME(name) NAME2(name)   // after the headers renamed it

#ifdef __GLIBC__
#define OWN(name) name
#define LIBC(name) ((__typeof__(&name))dlsym(RTLD_NEXT, NAME(name)))
#else
#define OWN(name) __wrap_##name
#define LIBC(name) (&__real_##name)
int __real_res_search(const char *, int, int, unsigned char *, int);
int __real_getnameinfo(const struct sockaddr *, socklen_t, char *, socklen_t, char *, socklen_t, int);
int __real_pclose(FILE *);
#endif

enum { LC_SEARCH = 1, LC_NAMEINFO, LC_PCLOSE };

// What every call starts with: which one it is, and what libc's did. The
// memory is the fiber's while it waits. A fiber that leaves first (its
// context ended) says so in state, and Go's thread frees the memory after
// the call; whoever comes second sees that the other was first.
typedef struct {
	int call;
	int state;
	int result;
	int err;    // its errno
	int herr;   // its h_errno
} lc_head;

enum { LC_RUNNING, LC_DONE, LC_LEFT };

static bool settle(lc_head *q, int state)
{
	int running = LC_RUNNING;
	return __atomic_compare_exchange_n(&q->state, &running, state, false, __ATOMIC_ACQ_REL, __ATOMIC_ACQUIRE);
}

typedef struct {
	lc_head head;
	char name[NS_MAXDNAME + 1];
	int class, type, anslen;
	unsigned char answer[];
} lc_search;

#define LC_ANSWER_MAX 65536   // PHP's buffer for an answer

typedef struct {
	lc_head head;
	struct sockaddr_storage addr;
	socklen_t addrlen;
	int flags;
	bool host, serv;   // which of the two names are asked for
	char hostname[NI_MAXHOST], servname[NI_MAXSERV];
} lc_nameinfo;

typedef struct {
	lc_head head;
	FILE *file;
} lc_pclose;

static void search(lc_search *q)
{
#ifdef __GLIBC__
	// A state of this call's own: the caller's goes with its fiber.
	struct __res_state state;
	memset(&state, 0, sizeof(state));
	if (res_ninit(&state) != 0) {
		q->head.result = -1;
		q->head.herr = NETDB_INTERNAL;
		return;
	}
	q->head.result = LIBC(res_nsearch)(&state, q->name, q->class, q->type, q->answer, q->anslen);
	q->head.herr = state.res_h_errno;
	res_nclose(&state);
#else
	q->head.result = LIBC(res_search)(q->name, q->class, q->type, q->answer, q->anslen);
	q->head.herr = h_errno;
#endif
}

void cairo_libc_call(void *call)
{
	lc_head *head = call;
	errno = 0;
	switch (head->call) {
	case LC_SEARCH:
		search(call);
		break;
	case LC_NAMEINFO: {
		lc_nameinfo *q = call;
		head->result = LIBC(getnameinfo)((struct sockaddr *)&q->addr, q->addrlen,
			q->host ? q->hostname : NULL, q->host ? sizeof(q->hostname) : 0,
			q->serv ? q->servname : NULL, q->serv ? sizeof(q->servname) : 0, q->flags);
		break;
	}
	case LC_PCLOSE:
		head->result = LIBC(pclose)(((lc_pclose *)call)->file);
		break;
	}
	head->err = errno;
	if (!settle(head, LC_DONE)) {
		free(head);
	}
}

enum { LC_MADE, LC_NOT_MADE, LC_ENDED };

// Has Go make call q while the fiber is parked. Made: q has what libc's
// call did, and is the caller's to free. Not made (the fiber cannot wait):
// q is the caller's, who makes the call. Ended: the context did, an
// exception is thrown, q is the caller's no more, and libc's call is made
// all the same.
static int handed(lc_head *q)
{
	int id = goLibcBegin(q);
	if (nb_handoff(NB_LIBC, id, 0) == 0) {
		return LC_MADE;
	}
	if (goLibcDrop(id)) {
		return LC_NOT_MADE;   // Go never took it
	}
	if (!settle(q, LC_LEFT)) {
		free(q);   // done just as the fiber left
	}
	return LC_ENDED;
}

#ifdef __GLIBC__
int OWN(res_nsearch)(res_state statp, const char *name, int class, int type, unsigned char *answer, int anslen)
#else
int OWN(res_search)(const char *name, int class, int type, unsigned char *answer, int anslen)
#endif
{
	lc_search *q = NULL;
	if (anslen > 0 && anslen <= LC_ANSWER_MAX && strlen(name) < sizeof(q->name) && nb_listed() != 0) {
		q = malloc(sizeof(*q) + (size_t)anslen);
	}
	int made = LC_NOT_MADE;
	if (q != NULL) {
		q->head = (lc_head){.call = LC_SEARCH};
		memcpy(q->name, name, strlen(name) + 1);
		q->class = class;
		q->type = type;
		q->anslen = anslen;
		made = handed(&q->head);
	}
	if (made == LC_ENDED) {
		h_errno = TRY_AGAIN;
		errno = ECANCELED;
		return -1;
	}
	if (made == LC_NOT_MADE) {
		free(q);
#ifdef __GLIBC__
		return NB_WATCHED("res_nsearch", LIBC(res_nsearch)(statp, name, class, type, answer, anslen));
#else
		return NB_WATCHED("res_search", LIBC(res_search)(name, class, type, answer, anslen));
#endif
	}
	int n = q->head.result;
	if (n > 0) {
		memcpy(answer, q->answer, (size_t)(n < anslen ? n : anslen));
	}
#ifdef __GLIBC__
	statp->res_h_errno = q->head.herr;
#endif
	h_errno = q->head.herr;
	errno = q->head.err;
	free(q);
	return n;
}

// Copies name into the caller's buffer, as getnameinfo() fills it.
static int name_out(const char *name, char *to, socklen_t len)
{
	if (to == NULL || len == 0) {
		return 0;
	}
	size_t n = strlen(name);
	if (n >= len) {
		return EAI_OVERFLOW;
	}
	memcpy(to, name, n + 1);
	return 0;
}

int OWN(getnameinfo)(const struct sockaddr *addr, socklen_t addrlen, char *host, socklen_t hostlen,
	char *serv, socklen_t servlen, int flags)
{
	lc_nameinfo *q = NULL;
	// Only a name that is asked for can wait: a number is written at once.
	if (addr != NULL && addrlen <= sizeof(q->addr) && !(flags & NI_NUMERICHOST) && host != NULL && hostlen > 0
		&& nb_listed() != 0) {
		q = calloc(1, sizeof(*q));
	}
	int made = LC_NOT_MADE;
	if (q != NULL) {
		q->head.call = LC_NAMEINFO;
		memcpy(&q->addr, addr, addrlen);
		q->addrlen = addrlen;
		q->flags = flags;
		q->host = true;
		q->serv = serv != NULL && servlen > 0;
		made = handed(&q->head);
	}
	if (made == LC_ENDED) {
		errno = ECANCELED;
		return EAI_SYSTEM;
	}
	if (made == LC_NOT_MADE) {
		free(q);
		return NB_WATCHED("getnameinfo", LIBC(getnameinfo)(addr, addrlen, host, hostlen, serv, servlen, flags));
	}
	int r = q->head.result;
	if (r == 0 && (r = name_out(q->hostname, host, hostlen)) == 0 && q->serv) {
		r = name_out(q->servname, serv, servlen);
	}
	errno = q->head.err;
	free(q);
	return r;
}

// Closes the pipe of a popen() stream and leaves its descriptor open on
// /dev/null for libc's pclose(), which Go's thread makes while this thread
// runs other fibers. libc's takes the stream off its list of popen()'s
// before it closes the descriptor, and a popen() of another fiber in
// between starts a child that keeps this pipe open: a program that reads to
// the end of its input (sendmail) then waits until that child is gone.
static void hang_up(FILE *file)
{
	int fd = fileno(file);
	int null = fd >= 0 ? open("/dev/null", O_RDWR | O_CLOEXEC) : -1;
	if (null < 0) {
		return;
	}
	fflush(file);
	dup3(null, fd, O_CLOEXEC);
	close(null);
}

int OWN(pclose)(FILE *file)
{
	lc_pclose *q = nb_listed() != 0 ? calloc(1, sizeof(*q)) : NULL;
	int made = LC_NOT_MADE;
	if (q != NULL) {
		q->head.call = LC_PCLOSE;
		q->file = file;
		hang_up(file);
		made = handed(&q->head);
	}
	if (made == LC_ENDED) {
		// The stream is closed all the same, and the child waited for: by
		// Go's thread, whenever it ends.
		errno = ECANCELED;
		return -1;
	}
	if (made == LC_NOT_MADE) {
		free(q);
		return NB_WATCHED("pclose", LIBC(pclose)(file));
	}
	int r = q->head.result;
	errno = q->head.err;
	free(q);
	return r;
}
