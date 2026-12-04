// A gate for each connection.
//
// An extension that takes turns lets one fiber of a thread in at a time,
// whatever it calls: right for every library, and no faster than the calls
// one after the other. Most libraries keep what a call is in the middle of
// with the connection, so two fibers on connections of their own disturb
// nothing, and two on the same one do. At this level the gate is the
// connection's: the object or the resource a call is made on. A fiber
// waits only for the one that is inside a call on the same connection.
//
// A library puts several objects on one connection (statements, channels):
// the connection of such a thing is its root (nonblock_roots.c). One that
// keeps something for the whole thread takes turns instead.

#include <php.h>
#include <zend_fibers.h>

#include "nonblock_each.h"
#include "nonblock_roots.h"

// A connection that a fiber is inside a call on, or that fibers wait for.
typedef struct {
	zend_fiber *fiber;                // inside; NULL: it left, and the first at the gate is next
	const zend_execute_data *frame;   // where it came in
	uint32_t depth;                   // its calls inside one another
	uint32_t waiting;                 // fibers at the gate
} nb_hold;

// The request's memory, as the connections and the fibers are.
static __thread HashTable *holds;   // a connection's address => its nb_hold
static __thread bool closed;        // the request shuts down: no gate from here on

static void hold_free(zval *v)
{
	efree(Z_PTR_P(v));
}

static zend_ulong at(const void *conn)
{
	return (zend_ulong)(uintptr_t)conn;
}

// The gate of a connection for nb_gate_wait(): its address, which is no
// entry's number.
static zend_long gate_of(const void *conn)
{
	return (zend_long)(uintptr_t)conn;
}

const void *nb_each_key(const zend_execute_data *ex, bool pdo)
{
	if (Z_TYPE(ex->This) == IS_OBJECT) {
		const void *dbh = pdo ? nb_pdo_connection(Z_OBJ(ex->This)) : NULL;
		return dbh != NULL ? dbh : nb_root_of(Z_OBJ(ex->This));
	}
	if (ZEND_CALL_NUM_ARGS(ex) < 1) {
		return NULL;
	}
	const zval *arg = ZEND_CALL_ARG(ex, 1);
	ZVAL_DEREF(arg);
	if (Z_TYPE_P(arg) == IS_OBJECT) {
		return nb_root_of(Z_OBJ_P(arg));
	}
	return Z_TYPE_P(arg) == IS_RESOURCE ? nb_root_of(Z_RES_P(arg)) : NULL;
}

const void *nb_each_object(zend_object *obj)
{
	const void *dbh = nb_pdo_connection(obj);
	return dbh != NULL ? dbh : nb_root_of(obj);
}

static nb_hold *hold_of(const void *conn)
{
	if (holds == NULL) {
		ALLOC_HASHTABLE(holds);
		zend_hash_init(holds, 16, NULL, hold_free, 0);
	}
	nb_hold *h = zend_hash_index_find_ptr(holds, at(conn));
	if (h == NULL) {
		h = ecalloc(1, sizeof(*h));
		zend_hash_index_add_new_ptr(holds, at(conn), h);
	}
	return h;
}

int nb_each_enter(const void *conn)
{
	if (closed) {
		return NB_EACH_PAST;
	}
	zend_fiber *fiber = nb_running_fiber();
	nb_hold *h = hold_of(conn);
	while (h->fiber != NULL && h->fiber != fiber) {
		if (nb_calls_back(h->fiber, h->frame)) {
			return NB_EACH_PAST;
		}
		h->waiting++;
		bool free = nb_gate_wait(gate_of(conn));
		// The request may have shut down under a fiber that PHP unwinds.
		h = holds != NULL ? zend_hash_index_find_ptr(holds, at(conn)) : NULL;
		if (h == NULL) {
			return free ? NB_EACH_PAST : NB_EACH_ENDED;
		}
		h->waiting--;
		if (!free) {
			if (h->fiber == NULL && h->waiting == 0) {
				zend_hash_index_del(holds, at(conn));
			}
			return NB_EACH_ENDED;
		}
	}
	if (h->fiber == NULL) {
		h->fiber = fiber;
		h->frame = EG(current_execute_data);
	}
	h->depth++;
	return NB_EACH_IN;
}

void nb_each_leave(const void *conn)
{
	nb_hold *h = holds != NULL ? zend_hash_index_find_ptr(holds, at(conn)) : NULL;
	if (h == NULL || h->fiber != nb_running_fiber() || --h->depth > 0) {
		return;
	}
	h->fiber = NULL;
	if (h->waiting > 0) {
		nb_gate_next(gate_of(conn));
	} else {
		zend_hash_index_del(holds, at(conn));
	}
}

bool nb_each_inside(const void *conn)
{
	if (conn == NULL) {
		return true;
	}
	const nb_hold *h = holds != NULL ? zend_hash_index_find_ptr(holds, at(conn)) : NULL;
	return h != NULL && h->fiber == EG(active_fiber);
}

static void forget(void)
{
	if (holds != NULL) {
		zend_hash_destroy(holds);
		FREE_HASHTABLE(holds);
		holds = NULL;
	}
}

void nb_each_shutdown(void)
{
	forget();
	closed = true;
}

void nb_each_request_end(void)
{
	holds = NULL;
	closed = false;
}
