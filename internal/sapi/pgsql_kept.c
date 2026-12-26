// Statements that PostgreSQL keeps prepared for a connection.
//
// With Cairo's default, pdo_pgsql runs a statement in one round trip
// (PQexecParams, pdo_pgsql_defaults.c), and the server parses and plans the
// same SQL again for every request. A connection made with the option
// 'cairo.keep_statements' has the server keep the statements it runs again
// and again: from a statement's fifth use it is prepared once, under a
// name of the connection's own, and run by that name from then on
// (PQexecPrepared), still in one round trip and with the same parameters.
// It is what the drivers of other languages do by themselves (pgjdbc's
// prepareThreshold and preparedStatementCacheQueries, whose numbers these
// are).
//
// It is done where pdo_pgsql calls libpq: the binary defines
// PQexecParams() (as it defines poll() for libpq's waits), so pdo_pgsql is
// as it is, and a statement object of PHP is kept by nobody. Every other
// connection's call goes to libpq as it came.
//
// Nothing of it can fail a statement that would have worked:
//   - A kept statement is run by its name only while the connection is in
//     no transaction. What the server can refuse for a prepared statement
//     alone (it is gone: DISCARD ALL, a pooler that gave the session
//     another server; its result has other columns now: a migration) is
//     refused before the statement runs, so outside a transaction the
//     statement is run again as it came and its caller sees one answer.
//     Inside a transaction that refusal would end the transaction. Only
//     those two refusals are taken for one: the server's own, told by what
//     no statement of an app can make it say (refused()).
//   - A name holds 64 random bits of its connection, so behind a pooler
//     that hands one server session to several clients a name is never
//     another client's statement.
//   - A connection keeps 256 statements and 1 MiB of their text, the one
//     used longest ago makes room, a statement of more than 16 KiB is never
//     kept, and a connection that lost its statements three times keeps
//     none any more.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <inttypes.h>
#include <pthread.h>
#include <stdint.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>

#include <php.h>
#if PHP_VERSION_ID >= 80200
#include <ext/random/php_random.h>
#else
#include <ext/standard/php_random.h>
#endif

#include <dlfcn.h>

#include "pgsql_kept.h"
#include "own.h"

#define KEPT_MAX 256           // statements of one connection
#define KEPT_FROM 5            // the use from which a statement is prepared
#define KEPT_QUERY_MAX 16384   // bytes of a statement that is kept
#define KEPT_BYTES_MAX (1 << 20)   // bytes of the statements of one connection
#define KEPT_LOST_MAX 3        // times the server may forget them all
#define KEPT_BUCKETS 256
#define KEPT_NAME 40           // "cairo_" + 16 + "_" + 8 + a zero
#define CONN_BUCKETS 64

// libpq's own types and numbers (libpq-fe.h, which a build of Cairo need
// not have: PHP's pdo_pgsql can be an extension that is loaded later).
typedef unsigned int Oid;
typedef struct pg_conn PGconn;
typedef struct pg_result PGresult;
#define PQ_COMMAND_OK 1      // PGRES_COMMAND_OK
#define PQ_FATAL_ERROR 7     // PGRES_FATAL_ERROR
#define PQ_IDLE 0            // PQTRANS_IDLE
#define PQ_SQLSTATE 'C'      // PG_DIAG_SQLSTATE
#define PQ_MESSAGE 'M'       // PG_DIAG_MESSAGE_PRIMARY
#define PQ_FUNCTION 'R'      // PG_DIAG_SOURCE_FUNCTION
#define PQ_PARAMS_MAX 65535

typedef PGresult *(*exec_params_fn)(PGconn *, const char *, int, const Oid *, const char *const *, const int *, const int *, int);

static struct {
	exec_params_fn exec_params;   // libpq's own, behind the binary's
	void (*finish)(PGconn *);
	void (*reset)(PGconn *);
	PGresult *(*prepare)(PGconn *, const char *, const char *, int, const Oid *);
	PGresult *(*exec_prepared)(PGconn *, const char *, int, const char *const *, const int *, const int *, int);
	PGresult *(*exec)(PGconn *, const char *);
	PGresult *(*close_prepared)(PGconn *, const char *);   // libpq 17 and newer, or NULL
	int (*result_status)(const PGresult *);
	char *(*error_field)(const PGresult *, int);
	int (*transaction_status)(const PGconn *);
	void (*clear)(PGresult *);
} pq;
static pthread_once_t pq_once = PTHREAD_ONCE_INIT;

// The static binary links libpq in, and scripts/build-static.sh has the
// linker rename the calls to the three functions below (--wrap): they come
// to __wrap_<name> here, and __real_<name> is libpq's. Elsewhere the dynamic
// linker binds a library's calls to the executable's definition first, and
// libpq's is the next one.
#ifdef CAIRO_STATIC_LIBPQ
#define CAIRO_HOOK(name) __wrap_##name
PGresult *__real_PQexecParams(PGconn *, const char *, int, const Oid *, const char *const *, const int *, const int *, int);
void __real_PQfinish(PGconn *);
void __real_PQreset(PGconn *);
PGresult *PQprepare(PGconn *, const char *, const char *, int, const Oid *);
PGresult *PQexecPrepared(PGconn *, const char *, int, const char *const *, const int *, const int *, int);
PGresult *PQexec(PGconn *, const char *);
#ifdef HAVE_PQCLOSEPREPARED
PGresult *PQclosePrepared(PGconn *, const char *);
#endif
int PQresultStatus(const PGresult *);
char *PQresultErrorField(const PGresult *, int);
int PQtransactionStatus(const PGconn *);
void PQclear(PGresult *);

static void find_pq(void)
{
	pq.exec_params = __real_PQexecParams;
	pq.finish = __real_PQfinish;
	pq.reset = __real_PQreset;
	pq.prepare = PQprepare;
	pq.exec_prepared = PQexecPrepared;
	pq.exec = PQexec;
#ifdef HAVE_PQCLOSEPREPARED
	pq.close_prepared = PQclosePrepared;
#endif
	pq.result_status = PQresultStatus;
	pq.error_field = PQresultErrorField;
	pq.transaction_status = PQtransactionStatus;
	pq.clear = PQclear;
}
#else
#define CAIRO_HOOK(name) name

// Once, at the first call that comes here: its caller has libpq loaded.
static void find_pq(void)
{
	pq.exec_params = (exec_params_fn)dlsym(RTLD_NEXT, "PQexecParams");
	pq.finish = (void (*)(PGconn *))dlsym(RTLD_NEXT, "PQfinish");
	pq.reset = (void (*)(PGconn *))dlsym(RTLD_NEXT, "PQreset");
	pq.prepare = (PGresult *(*)(PGconn *, const char *, const char *, int, const Oid *))dlsym(RTLD_DEFAULT, "PQprepare");
	pq.exec_prepared = (PGresult *(*)(PGconn *, const char *, int, const char *const *, const int *, const int *, int))dlsym(RTLD_DEFAULT, "PQexecPrepared");
	pq.exec = (PGresult *(*)(PGconn *, const char *))dlsym(RTLD_DEFAULT, "PQexec");
	pq.close_prepared = (PGresult *(*)(PGconn *, const char *))dlsym(RTLD_DEFAULT, "PQclosePrepared");
	pq.result_status = (int (*)(const PGresult *))dlsym(RTLD_DEFAULT, "PQresultStatus");
	pq.error_field = (char *(*)(const PGresult *, int))dlsym(RTLD_DEFAULT, "PQresultErrorField");
	pq.transaction_status = (int (*)(const PGconn *))dlsym(RTLD_DEFAULT, "PQtransactionStatus");
	pq.clear = (void (*)(PGresult *))dlsym(RTLD_DEFAULT, "PQclear");
}
#endif

PGresult *CAIRO_HOOK(PQexecParams)(PGconn *, const char *, int, const Oid *, const char *const *, const int *, const int *, int);

static bool pq_ready;

// Whether pdo_pgsql's calls come here and all of libpq that keeping needs
// is there. A binary that was linked without listing its PQexecParams() for
// the libraries loaded later (the Makefile does) is not asked by a
// pdo_pgsql that PHP loads as an extension: the option then does nothing,
// and the server's output says so once.
static void check_pq(void)
{
	pthread_once(&pq_once, find_pq);
	pq_ready = pq.exec_params != NULL && pq.prepare != NULL && pq.exec_prepared != NULL && pq.exec != NULL
		&& pq.result_status != NULL && pq.error_field != NULL && pq.transaction_status != NULL && pq.clear != NULL;
#ifndef CAIRO_STATIC_LIBPQ
	pq_ready = pq_ready && dlsym(RTLD_DEFAULT, "PQexecParams") == (void *)CAIRO_HOOK(PQexecParams);
#endif
	if (!pq_ready) {
		fprintf(stderr, "cairo: 'cairo.keep_statements' has no effect in this build: pdo_pgsql's calls do not pass through the binary\n");
	}
}

static bool pq_whole(void)
{
	static pthread_once_t once = PTHREAD_ONCE_INIT;
	pthread_once(&once, check_pq);
	return pq_ready;
}

// A statement that the server has prepared. Its bucket's chain owns it,
// and the list by its last use only points to it.
LIBC_SLOT(struct kept_stmt, stmt_slot);
typedef struct kept_stmt {
	stmt_slot next;                    // in its bucket
	struct kept_stmt *older, *newer;   // by its last use
	uint64_t hash;
	size_t len;
	int nparams;
	uint32_t id;                       // its name's number
	LIBC_MEM(Oid) types;
	LIBC_MEM(char) query;              // with its zero
} kept_stmt;

// Lets go of what s owns. s itself goes with its owner.
static void stmt_end(kept_stmt *s)
{
	libc_mem_drop(s->types);
	libc_mem_drop(s->query);
}

// A connection that keeps its statements. It is its PHP thread's, as the
// PDO that holds the connection is, and libc's memory: a persistent
// connection outlives its PHP request.
LIBC_SLOT(struct kept_conn, conn_slot);
typedef struct kept_conn {
	conn_slot next;
	PGconn *conn;
	uint64_t tag;          // the random part of its names
	uint32_t ids;          // names given out
	int count;
	size_t bytes;          // of the text of its statements
	int lost;              // times the server had none of them any more
	bool off;              // lost too often: every call goes as it came
	// A call of this file's that asks the server waits on its fiber. busy:
	// one is under way, and a call that another fiber makes on the
	// connection meanwhile goes as it came. gone: the connection was
	// finished, reset or told to keep nothing under that call, which frees
	// this when it is back (leave()).
	bool busy;
	bool gone;
	kept_stmt *oldest, *newest;
	stmt_slot buckets[KEPT_BUCKETS];
	// The statements seen and not prepared: the hash and its uses, one for
	// each place (seen_at()).
	uint64_t seen[KEPT_BUCKETS];
	uint8_t uses[KEPT_BUCKETS];
} kept_conn;

static __thread conn_slot conns[CONN_BUCKETS];
static __thread int conns_kept;   // 0: no connection of this thread keeps anything
// Those whose connection went under a call of this file's, which frees
// them when it is back (leave()).
static __thread conn_slot conns_gone;

static conn_slot *conn_place(const PGconn *conn)
{
	conn_slot *at = &conns[((uintptr_t)conn >> 6) % CONN_BUCKETS];
	while (libc_in(*at) != NULL && libc_in(*at)->conn != conn) {
		at = &libc_in(*at)->next;
	}
	return at;
}

static void name_of(const kept_conn *k, const kept_stmt *s, char name[KEPT_NAME])
{
	snprintf(name, KEPT_NAME, "cairo_%016" PRIx64 "_%" PRIx32, k->tag, s->id);
}

// Takes s out of the table and frees it.
static void let_go(kept_conn *k, kept_stmt *s)
{
	stmt_slot *at = &k->buckets[s->hash % KEPT_BUCKETS];
	while (libc_in(*at) != s) {
		at = &libc_in(*at)->next;
	}
	*(s->older != NULL ? &s->older->newer : &k->oldest) = s->newer;
	*(s->newer != NULL ? &s->newer->older : &k->newest) = s->older;
	k->count--;
	k->bytes -= s->len;
	OWN_LIBC_ONE(kept_stmt, out);
	libc_take(out, *at);
	libc_move(*at, libc_at(out).next);
	stmt_end(&libc_at(out));
}

static void newest(kept_conn *k, kept_stmt *s)
{
	s->newer = NULL;
	s->older = k->newest;
	*(k->newest != NULL ? &k->newest->newer : &k->oldest) = s;
	k->newest = s;
}

// Lets go of s, and has the server do the same where it still has it: with
// the protocol's own message where libpq has it (17 and newer), which a
// pooler that follows a client's statements sees, and else with SQL, whose
// name is made here of hex digits alone. The statement is out of the table
// before the server is asked, which waits on the fiber.
static void forget(kept_conn *k, kept_stmt *s, bool on_server)
{
	char sql[KEPT_NAME + 16], name[KEPT_NAME];
	name_of(k, s, name);
	let_go(k, s);
	if (!on_server || k->gone) {
		return;
	}
	snprintf(sql, sizeof(sql), "DEALLOCATE %s", name);
	PGresult *res = pq.close_prepared != NULL ? pq.close_prepared(k->conn, name) : pq.exec(k->conn, sql);
	if (res != NULL) {
		pq.clear(res);
	}
}

static void forget_all(kept_conn *k, bool on_server)
{
	while (k->oldest != NULL) {
		forget(k, k->oldest, on_server);
	}
	memset(k->seen, 0, sizeof(k->seen));
	memset(k->uses, 0, sizeof(k->uses));
}

// A call of PQexecParams(): its arguments, and what this file adds to them
// for a statement that may be kept.
typedef struct {
	const char *command;
	int nparams;
	const Oid *types;
	const char *const *values;
	const int *lengths, *formats;
	int result_format;
	uint64_t hash;
	size_t len;
} kept_call;

static Oid type_of(const kept_call *c, int i)
{
	return c->types != NULL ? c->types[i] : 0;
}

// FNV-1a over the statement's text and the types of its parameters, with
// the text's length. False for a text that is too long to keep.
static bool hash_of(kept_call *c)
{
	uint64_t h = 14695981039346656037ULL;
	size_t n = 0;
	for (; c->command[n] != '\0'; n++) {
		if (n == KEPT_QUERY_MAX) {
			return false;
		}
		h = (h ^ (unsigned char)c->command[n]) * 1099511628211ULL;
	}
	for (int i = 0; i < c->nparams; i++) {
		h = (h ^ type_of(c, i)) * 1099511628211ULL;
	}
	c->hash = (h ^ (uint64_t)c->nparams) * 1099511628211ULL;
	c->len = n;
	return true;
}

static bool same(const kept_stmt *s, const kept_call *c)
{
	if (s->len != c->len || s->nparams != c->nparams || memcmp(libc_mem_of(s->query), c->command, c->len) != 0) {
		return false;
	}
	for (int i = 0; i < c->nparams; i++) {
		if (libc_mem_at(s->types, i) != type_of(c, i)) {
			return false;
		}
	}
	return true;
}

// Has the server prepare the statement and keeps it. NULL when the server
// refused it (its caller then gets that answer for its own call) or there
// is no memory.
static kept_stmt *prepare(kept_conn *k, const kept_call *c)
{
	OWN_LIBC_ONE(kept_stmt, made);
	if (!libc_one(made)) {
		return NULL;
	}
	kept_stmt *s = &libc_at(made);
	if (!libc_mem_new(s->types, (size_t)c->nparams) || !libc_mem_new(s->query, c->len + 1)) {
		stmt_end(s);
		return NULL;
	}
	s->hash = c->hash;
	s->len = c->len;
	s->nparams = c->nparams;
	s->id = k->ids++;
	for (int i = 0; i < c->nparams; i++) {
		libc_mem_at(s->types, i) = type_of(c, i);
	}
	libc_mem_write(s->query, 0, c->command, c->len + 1);
	char name[KEPT_NAME];
	name_of(k, s, name);
	PGresult *res = pq.prepare(k->conn, name, c->command, c->nparams, c->types);
	bool ok = res != NULL && pq.result_status(res) == PQ_COMMAND_OK;
	if (res != NULL) {
		pq.clear(res);
	}
	while (ok && !k->gone && k->oldest != NULL && (k->count == KEPT_MAX || k->bytes + s->len > KEPT_BYTES_MAX)) {
		forget(k, k->oldest, true);
	}
	if (!ok || k->gone) {
		stmt_end(s);
		return NULL;
	}
	stmt_slot *head = &k->buckets[s->hash % KEPT_BUCKETS];
	libc_move(s->next, *head);
	libc_keep(*head, made);
	newest(k, s);
	k->count++;
	k->bytes += s->len;
	return s;
}

// The count of a statement that is not prepared. It has two places, and
// takes the one with fewer uses from the statement that had it: two
// statements that are run in turn do not keep each other from being
// counted.
static uint8_t *seen_at(kept_conn *k, uint64_t hash)
{
	size_t a = (hash >> 32) % KEPT_BUCKETS, b = (hash >> 48) % KEPT_BUCKETS;
	if (k->seen[a] == hash) {
		return &k->uses[a];
	}
	if (k->seen[b] == hash) {
		return &k->uses[b];
	}
	size_t place = k->uses[a] <= k->uses[b] ? a : b;
	k->seen[place] = hash;
	k->uses[place] = 0;
	return &k->uses[place];
}

// The kept statement to run this call by, or NULL for a call that goes as
// it came: in a transaction, a statement not seen often enough yet, one
// that is too long or that the server would not prepare.
static kept_stmt *kept_for(kept_conn *k, kept_call *c)
{
	if (c->command == NULL || c->nparams < 0 || c->nparams > PQ_PARAMS_MAX
		|| pq.transaction_status(k->conn) != PQ_IDLE || !hash_of(c)) {
		return NULL;
	}
	for (kept_stmt *s = libc_in(k->buckets[c->hash % KEPT_BUCKETS]); s != NULL; s = libc_in(s->next)) {
		if (s->hash == c->hash && same(s, c)) {
			if (s != k->newest) {
				*(s->older != NULL ? &s->older->newer : &k->oldest) = s->newer;
				s->newer->older = s->older;
				newest(k, s);
			}
			return s;
		}
	}
	uint8_t *uses = seen_at(k, c->hash);
	if (*uses == UINT8_MAX || ++*uses < KEPT_FROM) {
		return NULL;
	}
	kept_stmt *s = prepare(k, c);
	// One that the server refused is not tried again while it has its place.
	*uses = s != NULL ? 0 : UINT8_MAX;
	return s;
}

// What the server refused a kept statement for, where it is nothing the
// statement itself did. Both refusals come before the statement has run,
// and each is told by more than its SQLSTATE, which a statement of the
// app's can end with too (an EXECUTE of a name that is not there, a feature
// the server has not): no statement by this one's name, which holds the
// connection's random bits (the session's statements are gone), and the
// plan cache's own refusal of a result whose columns are others now, by the
// function of the server that raised it, which no language setting
// translates.
enum { KEPT_RAN, KEPT_GONE, KEPT_CHANGED };

static int refused(const PGresult *res, const char *name)
{
	const char *state = res != NULL && pq.result_status(res) == PQ_FATAL_ERROR ? pq.error_field(res, PQ_SQLSTATE) : NULL;
	if (state == NULL) {
		return KEPT_RAN;
	}
	if (strcmp(state, "26000") == 0) {
		const char *message = pq.error_field(res, PQ_MESSAGE);
		return message != NULL && strstr(message, name) != NULL ? KEPT_GONE : KEPT_RAN;
	}
	if (strcmp(state, "0A000") == 0) {
		const char *by = pq.error_field(res, PQ_FUNCTION);
		return by != NULL && strcmp(by, "RevalidateCachedQuery") == 0 ? KEPT_CHANGED : KEPT_RAN;
	}
	return KEPT_RAN;
}

// The end of a call that asked the server. Frees k when its connection
// went meanwhile (drop() left it with those that are gone).
static void leave(kept_conn *k)
{
	k->busy = false;
	if (!k->gone) {
		return;
	}
	conn_slot *at = &conns_gone;
	while (libc_in(*at) != NULL && libc_in(*at) != k) {
		at = &libc_in(*at)->next;
	}
	if (libc_in(*at) == NULL) {
		return;
	}
	OWN_LIBC_ONE(kept_conn, out);
	libc_take(out, *at);
	libc_move(*at, libc_at(out).next);
	forget_all(&libc_at(out), false);
}

// The statement by its kept name, where it has one and the server still
// knows it: *res is then its answer. False for one that goes as it came.
static bool run_kept(kept_conn *k, kept_call *c, PGresult **res)
{
	kept_stmt *s = kept_for(k, c);
	if (s == NULL || k->gone) {
		return false;
	}
	char name[KEPT_NAME];
	name_of(k, s, name);
	*res = pq.exec_prepared(k->conn, name, c->nparams, c->values, c->lengths, c->formats, c->result_format);
	int why = k->gone ? KEPT_RAN : refused(*res, name);
	if (why == KEPT_RAN) {
		return true;
	}
	pq.clear(*res);
	if (why == KEPT_CHANGED) {
		forget(k, s, true);
	} else {
		forget_all(k, false);
		k->off = ++k->lost >= KEPT_LOST_MAX;
	}
	return false;
}

PGresult *CAIRO_HOOK(PQexecParams)(PGconn *conn, const char *command, int nparams, const Oid *types,
	const char *const *values, const int *lengths, const int *formats, int result_format)
{
	pthread_once(&pq_once, find_pq);
	if (pq.exec_params == NULL) {
		return NULL;   // no libpq behind the binary's: nobody that calls this has one
	}
	kept_conn *k = conns_kept > 0 ? libc_in(*conn_place(conn)) : NULL;
	if (k != NULL && !k->off && !k->busy) {
		kept_call call = {command, nparams, types, values, lengths, formats, result_format, 0, 0};
		PGresult *res = NULL;
		k->busy = true;
		bool ran = run_kept(k, &call, &res);
		leave(k);
		if (ran) {
			return res;
		}
	}
	return pq.exec_params(conn, command, nparams, types, values, lengths, formats, result_format);
}

// The connection keeps nothing from here on. Its statements are let go of
// on the server too where on_server asks and the connection is in no
// transaction, which a DEALLOCATE that failed would end.
static void drop(PGconn *conn, bool on_server)
{
	conn_slot *at = conns_kept > 0 ? conn_place(conn) : NULL;
	if (at == NULL || libc_in(*at) == NULL) {
		return;
	}
	OWN_LIBC_ONE(kept_conn, out);
	libc_take(out, *at);
	libc_move(*at, libc_at(out).next);
	conns_kept--;
	kept_conn *k = &libc_at(out);
	if (k->busy) {
		k->gone = true;   // the call that is under way frees it
		libc_move(k->next, conns_gone);
		libc_keep(conns_gone, out);
		return;
	}
	if (on_server && pq.transaction_status(conn) == PQ_IDLE) {
		k->busy = true;   // nobody finds it any more: for forget()'s sake
		forget_all(k, true);
	}
	forget_all(k, false);
}

void CAIRO_HOOK(PQfinish)(PGconn *conn)
{
	pthread_once(&pq_once, find_pq);
	drop(conn, false);
	if (pq.finish != NULL) {
		pq.finish(conn);
	}
}

// A connection that is made anew has a new session, with no statements.
void CAIRO_HOOK(PQreset)(PGconn *conn)
{
	pthread_once(&pq_once, find_pq);
	kept_conn *k = conns_kept > 0 ? libc_in(*conn_place(conn)) : NULL;
	if (k != NULL && k->busy) {
		drop(conn, false);
	} else if (k != NULL) {
		forget_all(k, false);
	}
	if (pq.reset != NULL) {
		pq.reset(conn);
	}
}

void cairo_pgsql_keep(void *conn, bool on)
{
	if (conn == NULL || !pq_whole()) {
		return;
	}
	conn_slot *at = conn_place(conn);
	if (libc_in(*at) != NULL) {
		if (!on) {
			drop(conn, true);
		}
		return;
	}
	if (!on) {
		return;
	}
	OWN_LIBC_ONE(kept_conn, made);
	if (!libc_one(made) || php_random_bytes_silent(&libc_at(made).tag, sizeof(libc_at(made).tag)) == FAILURE) {
		return;
	}
	libc_at(made).conn = conn;
	libc_keep(*at, made);   // the end of its chain, which held nothing
	conns_kept++;
}
