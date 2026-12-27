// The waits inside libc, on a thread of Go's.
//
// Some of libc's calls wait in code of libc's own, where nothing of the
// binary's is called: the resolver's question for a DNS record
// (dns_get_record(), checkdnsrr(), getmxrr()) and the name of an address
// (gethostbyaddr()). The binary defines those calls: a listed one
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
#include <netdb.h>
#include <resolv.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <sys/socket.h>

#include <php.h>

#include "_cgo_export.h"
#include "nonblock.h"
#include "nonblock_libc.h"

#define NAME2(name) #name
#define NAME(name) NAME2(name)   // after the headers renamed it

#ifdef __GLIBC__
#define OURS(name) name
#define LIBC(name) next_##name()
// libc's own, by the type that libc's header has for it.
#define NEXT(name) \
	static __typeof__(&name) next_##name(void) \
	{ \
		return (__typeof__(&name))dlsym(RTLD_NEXT, NAME(name)); \
	}
NEXT(res_nsearch)
NEXT(getnameinfo)
#else
#define OURS(name) __wrap_##name
#define LIBC(name) (&__real_##name)
int __real_res_search(const char *, int, int, unsigned char *, int);
int __real_getnameinfo(const struct sockaddr *, socklen_t, char *, socklen_t, char *, socklen_t, int);
#endif

#include "own.h"

enum { LC_SEARCH = 1, LC_NAMEINFO };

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

// The call's memory for the side that comes second, and nothing for the
// one that was first.
static void *second(void *call, int state)
{
	return settle(call, state) ? NULL : call;
}
// unsafe: a call's memory has two sides, its fiber and Go's thread, and
// each says once that it is through with it (settle()): the exchange lets
// one of them be first, and the memory is the other's to free.
MAKES_LIBC(second);

// A call that its fiber gave to Go, as the fiber has it back.
static void *back(void *call)
{
	return call;
}
// unsafe: handed() says whose a call is that was given to Go: made, or
// never taken by Go, it is its fiber's again and nobody else has it.
MAKES_LIBC(back);

// The room for the name with its zero: a multiple of 8, because libc reads
// the answer behind it as a header of words.
#define LC_NAME ((NS_MAXDNAME + 1 + 7) / 8 * 8)

typedef struct {
	lc_head head;
	int class, type, anslen;
	char bytes[];   // the name with its zero in LC_NAME bytes, then room for the answer
} lc_search;

#define LC_ANSWER_MAX 65536   // PHP's buffer for an answer

// What libc's call did.
typedef struct {
	int result;
	int err;
	int herr;
} lc_did;

typedef struct {
	lc_head head;
	struct sockaddr_storage addr;
	socklen_t addrlen;
	int flags;
	bool host, serv;   // which of the two names are asked for
	char hostname[NI_MAXHOST], servname[NI_MAXSERV];
} lc_nameinfo;

// The same for a call that is one element, which libc_give() gave to Go.
static lc_nameinfo *back_one(lc_nameinfo *call)
{
	return call;
}
// unsafe: as back(): made, or never taken by Go, the call is its fiber's
// again and nobody else has it.
MAKES_LIBC_ONE(back_one);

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
	q->head.result = LIBC(res_nsearch)(&state, q->bytes, q->class, q->type, (unsigned char *)q->bytes + LC_NAME, q->anslen);
	q->head.herr = state.res_h_errno;
	res_nclose(&state);
#else
	q->head.result = LIBC(res_search)(q->bytes, q->class, q->type, (unsigned char *)q->bytes + LC_NAME, q->anslen);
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
	}
	head->err = errno;
	cairo_libc_unmade(call);
}

void cairo_libc_unmade(void *call)
{
	OWN_LIBC(lc_head, mine);
	libc_new(mine, second, call, LC_DONE);
}

enum { LC_MADE, LC_NOT_MADE, LC_ENDED };

// Has Go make call q while the fiber is parked. Made: q has what libc's
// call did, and is the caller's again (back()). Not made (the fiber cannot
// wait): q is the caller's again, who makes the call. Ended: the context
// did, an exception is thrown, q is the caller's no more, and libc's call
// is made all the same.
static int handed(lc_head *q)
{
	int id = goLibcBegin(q);
	if (nb_handoff(NB_LIBC, id, 0) == 0) {
		return LC_MADE;
	}
	if (goLibcDrop(id)) {
		return LC_NOT_MADE;   // Go never took it
	}
	OWN_LIBC(lc_head, mine);
	libc_new(mine, second, q, LC_LEFT);   // done just as the fiber left: freed here
	return LC_ENDED;
}

// Has Go ask the resolver while the fiber is parked, with the name copied
// and room of the call's own for the answer. Made: did has what libc's
// call did, and answer its answer.
static int search_handed(const char *name, int class, int type, unsigned char *answer, int anslen, lc_did *did)
{
	OWN_LIBC_TAILED(lc_search, made);
	if (!libc_tailed_new(made, LC_NAME + (size_t)anslen)) {
		return LC_NOT_MADE;
	}
	libc_tailed_set(made, head.call, LC_SEARCH);
	libc_tailed_set(made, class, class);
	libc_tailed_set(made, type, type);
	libc_tailed_set(made, anslen, anslen);
	libc_tailed_write(made, bytes, 0, name, strlen(name) + 1);
	lc_search *sent = libc_tailed_give(made);
	int how = handed(&sent->head);
	if (how == LC_ENDED) {
		return how;
	}
	OWN_LIBC(lc_search, q);
	libc_new(q, back, sent);
	if (how == LC_MADE) {
		*did = (lc_did){libc_of(q)->head.result, libc_of(q)->head.err, libc_of(q)->head.herr};
		if (did->result > 0) {
			memcpy(answer, libc_of(q)->bytes + LC_NAME, (size_t)(did->result < anslen ? did->result : anslen));
		}
	}
	return how;
}

#ifdef __GLIBC__
int OURS(res_nsearch)(res_state statp, const char *name, int class, int type, unsigned char *answer, int anslen)
#else
int OURS(res_search)(const char *name, int class, int type, unsigned char *answer, int anslen)
#endif
{
	int made = LC_NOT_MADE;
	lc_did did = {0};
	if (anslen > 0 && anslen <= LC_ANSWER_MAX && strlen(name) <= NS_MAXDNAME && nb_listed() != 0) {
		made = search_handed(name, class, type, answer, anslen, &did);
	}
	if (made == LC_ENDED) {
		h_errno = TRY_AGAIN;
		errno = ECANCELED;
		return -1;
	}
	if (made == LC_NOT_MADE) {
#ifdef __GLIBC__
		return NB_WATCHED("res_nsearch", LIBC(res_nsearch)(statp, name, class, type, answer, anslen));
#else
		return NB_WATCHED("res_search", LIBC(res_search)(name, class, type, answer, anslen));
#endif
	}
#ifdef __GLIBC__
	statp->res_h_errno = did.herr;
#endif
	h_errno = did.herr;
	errno = did.err;
	return did.result;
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

// What getnameinfo() is asked, and where its names go.
typedef struct {
	const struct sockaddr *addr;
	socklen_t addrlen;
	char *host;
	socklen_t hostlen;
	char *serv;
	socklen_t servlen;
	int flags;
} lc_asked;

// Has Go ask for the names while the fiber is parked, with the address
// copied and room of the call's own for the names. Made: did has what
// libc's call did, with the names copied out where it found them.
static int nameinfo_handed(const lc_asked *a, lc_did *did)
{
	OWN_LIBC_ONE(lc_nameinfo, made);
	if (!libc_one(made)) {
		return LC_NOT_MADE;
	}
	libc_at(made).head.call = LC_NAMEINFO;
	memcpy(&libc_at(made).addr, a->addr, a->addrlen);
	libc_at(made).addrlen = a->addrlen;
	libc_at(made).flags = a->flags;
	libc_at(made).host = true;
	libc_at(made).serv = a->serv != NULL && a->servlen > 0;
	lc_nameinfo *sent;
	libc_give(sent, made);
	int how = handed(&sent->head);
	if (how == LC_ENDED) {
		return how;
	}
	OWN_LIBC_ONE(lc_nameinfo, q);
	libc_one_new(q, back_one, sent);
	if (how == LC_MADE) {
		int r = libc_at(q).head.result;
		if (r == 0 && (r = name_out(libc_at(q).hostname, a->host, a->hostlen)) == 0 && libc_at(q).serv) {
			r = name_out(libc_at(q).servname, a->serv, a->servlen);
		}
		*did = (lc_did){.result = r, .err = libc_at(q).head.err};
	}
	return how;
}

int OURS(getnameinfo)(const struct sockaddr *addr, socklen_t addrlen, char *host, socklen_t hostlen,
	char *serv, socklen_t servlen, int flags)
{
	int made = LC_NOT_MADE;
	lc_did did = {0};
	// Only a name that is asked for can wait: a number is written at once.
	if (addr != NULL && addrlen <= sizeof(struct sockaddr_storage) && !(flags & NI_NUMERICHOST) && host != NULL
		&& hostlen > 0 && nb_listed() != 0) {
		lc_asked asked = {addr, addrlen, host, hostlen, serv, servlen, flags};
		made = nameinfo_handed(&asked, &did);
	}
	if (made == LC_ENDED) {
		errno = ECANCELED;
		return EAI_SYSTEM;
	}
	if (made == LC_NOT_MADE) {
		return NB_WATCHED("getnameinfo", LIBC(getnameinfo)(addr, addrlen, host, hostlen, serv, servlen, flags));
	}
	errno = did.err;
	return did.result;
}
