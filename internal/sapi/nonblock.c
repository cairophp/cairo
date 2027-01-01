// Waits of any extension on the fiber, by the extension that runs.
//
// Cairo defines libc's waiting calls in its own binary (nonblock_calls.c,
// nonblock_sockets.c).
// Each call asks here which PHP function runs now: an internal function
// knows the extension that declared it. When that extension (or that one
// function) is on the thread's list (cairo_nonblocking(), from the list in
// nonblocking.php and App::nonBlocking()) and a Cairo fiber runs, a call
// that would block parks the fiber. Every other call, of every other
// thread, goes straight to the kernel.
//
// A listed function carries a mark, in a reserved pointer of the function,
// so the question costs one load. An entry is concurrent or takes turns:
// the functions of an extension that takes turns are wrapped, and while a
// fiber of the thread is inside one, another that calls one waits there.
// The library then sees one call at a time on a thread, as it does while
// its waits block the thread: its locks, what it keeps for the thread and
// a connection that requests share need no review. A concurrent entry
// with a limit is the same gate with more places: a library that takes
// only so many calls of a thread at once (Oracle's client). An entry with
// a gate for each connection (NB_EACH, nonblock_each.c) lets one fiber at
// a time into a call on a connection, and fibers on other connections go
// on: for a library that keeps what it is in the middle of with the
// connection. The objects that share a connection are tied to it
// (nonblock_roots.c).

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <pthread.h>
#include <stdio.h>
#include <string.h>

#include <php.h>
#include <zend_exceptions.h>
#include <zend_extensions.h>
#include <zend_fibers.h>
#include <ext/pdo/php_pdo_driver.h>

#include "hooks.h"
#include "nonblock.h"
#include "nonblock_each.h"
#include "nonblock_free.h"
#include "nonblock_roots.h"
#include "nonblock_sqlite.h"
#include "pending.h"
#include "_cgo_export.h"
#include "own.h"

// ---- the entries of the process, and the mark of a listed function ----

#define NB_MAX 192   // below NB_PAIRED: nb_owner (nonblock_calls.c) has an entry in a byte
#define NB_NONE 0xffff   // no entry
#define NB_STACK ((zend_fiber *)(uintptr_t)1)   // who is inside when no fiber is: the thread's own stack

typedef struct {
	char name[128];   // as listed, lower case: "ext", "ext:function", "ext:class::method", "pdo:driver"
	char driver[32];  // of a PDO entry
	bool wrapped;     // its functions are wrapped for the gate
	bool sqlite;      // SQLite's, through PDO or ext/sqlite3
} nb_entry;

// A function is under the entry that names it when the thread has that
// one on its list, and else under its extension's: which of the two an app
// listed first makes no difference, and each thread goes by its own list.
LIBC_SLOT(struct nb_fn, nb_fn_slot);
typedef struct nb_fn {
	zif_handler orig;   // the function's own handler once nb_turn stands in for it
	uint16_t own;       // the entry that names the function
	uint16_t module;    // the entry of its whole extension
	bool pdo;           // one of PDO's: the entry of its connection's driver comes first
	nb_fn_slot next;    // in marks
} nb_fn;

// What an entry is of the functions it marks.
typedef enum { NB_OWN, NB_MODULE, NB_DRIVER } nb_kind;

static int nb_slot = -1;   // which reserved pointer of a function is its nb_fn: Cairo's one (cairo_reserved_pointer())
static pthread_mutex_t nb_mu = PTHREAD_MUTEX_INITIALIZER;   // the entries, and the marking of functions
static nb_entry nb_entries[NB_MAX];
static int nb_entry_count;
// Every mark, for the life of the process (under nb_mu). PHP frees its
// function tables when it shuts down, and a mark that only a function
// pointed to would be memory that nothing knows of any more.
static nb_fn_slot marks;
static bool nb_methods;   // a marked function is a method: classes of an app may have copies of it

// ---- the calling thread ----

#define NB_PLACES 64   // the most fibers a gate lets in

typedef struct {
	zend_fiber *fiber;   // a fiber inside the extension
	uint32_t depth;      // its calls inside one another
	const zend_execute_data *frame;   // where it came in: what runs above it is the extension's doing
} nb_inside;

// The gate of an entry that takes turns (one place) or has a limit.
typedef struct {
	LIST(nb_inside) in;  // the fibers inside, of places at most
	uint16_t places;     // 0: no gate
	uint32_t waiting;    // fibers at the gate
} nb_gate;

static __thread uint8_t nb_on[NB_MAX];   // an entry's flags on this thread; 0: not listed here
static __thread bool nb_any;
static __thread bool nb_settled;         // this PHP request has its list
static __thread uint8_t nb_pdo[16];      // its PDO entries
static __thread int nb_pdo_count;
// The driver that was asked for last and its entry here (-1: not listed).
// PDO's functions are every driver's, so where one driver is listed the calls
// on a connection of another one are asked about too.
static __thread const pdo_driver_t *nb_driver;
static __thread int nb_driver_entry;
REQUEST_STRUCTS(nb_gate, nb_gates, NB_MAX);
static __thread int64_t nb_watch_ns;     // App::detectBlocking()'s threshold; 0: off
REQUEST_PTR(zend_function *, turn_wait_fn);   // Turns::wait and next of this PHP request
REQUEST_PTR(zend_function *, turn_next_fn);

// A name of a report, as Go's functions take one.
static char *for_go(const char *text)
{
	// unsafe: Go copies the names of a report into strings of its own
	// (goNonblockBlocked and goNonblockShared in nonblock.go) and writes none.
	return unsafe_not_const(text);
}

// The place of a fiber inside gate g, or -1.
static int inside(const nb_gate *g, const zend_fiber *fiber)
{
	for (uint32_t i = 0; i < list_count(&g->in); i++) {
		if (list_at(&g->in, i).fiber == fiber) {
			return (int)i;
		}
	}
	return -1;
}

static int lower_eq(const char *a, size_t an, const char *b)
{
	if (an != strlen(b)) {
		return 0;
	}
	for (size_t i = 0; i < an; i++) {
		if (zend_tolower_ascii(a[i]) != b[i]) {
			return 0;
		}
	}
	return 1;
}

// Whether a call that connects (new PDO(), PDO::connect()) names this
// driver: PDO finds the driver in the DSN, and the connection has none
// until the connect is done. A DSN that names a file or an alias of
// php.ini ("uri:...", a name with no colon) is left to PDO: its connect
// blocks as usual.
static int connects_with(const zend_execute_data *ex, const char *driver)
{
	const zend_string *fn = ex->func->common.function_name;
	if (!zend_string_equals_literal(fn, "__construct") && !zend_string_equals_literal(fn, "connect")) {
		return 0;
	}
	if (ZEND_CALL_NUM_ARGS(ex) < 1 || Z_TYPE_P(call_arg(ex, 1)) != IS_STRING) {
		return 0;
	}
	const zend_string *dsn = Z_STR_P(call_arg(ex, 1));
	size_t n = strlen(driver);
	return ZSTR_LEN(dsn) > n && ZSTR_VAL(dsn)[n] == ':' && memcmp(ZSTR_VAL(dsn), driver, n) == 0;
}

// PDOStatement, for which PDO has no getter: found once, from the first
// object of it, and there for as long as PHP is.
static const zend_class_entry *statement_class(const zend_class_entry *of)
{
	static const zend_class_entry *found;
	const zend_class_entry *ce = __atomic_load_n(&found, __ATOMIC_RELAXED);
	if (ce != NULL) {
		return ce;
	}
	for (ce = of; ce != NULL && !zend_string_equals_literal_ci(ce->name, "PDOStatement"); ce = ce->parent) {
	}
	if (ce != NULL) {
		__atomic_store_n(&found, ce, __ATOMIC_RELAXED);
	}
	return ce;
}

// The connection of a PDO object, its own or its statement's, or NULL: of
// an object that is neither, of a statement that never had one, and of one
// whose connection went before it (at request shutdown, in the collector).
static const pdo_dbh_t *dbh_of(zend_object *obj)
{
	if (instanceof_function(obj->ce, php_pdo_get_dbh_ce())) {
		return php_pdo_dbh_fetch_inner(obj);
	}
	const zend_class_entry *ce = statement_class(obj->ce);
	if (ce == NULL || !instanceof_function(obj->ce, ce)) {
		return NULL;
	}
	const pdo_stmt_t *stmt = php_pdo_stmt_fetch_object(obj);
#if PHP_VERSION_ID >= 80500
	const zend_object *owner = stmt->database_object_handle;
#else
	const zend_object *owner = Z_TYPE(stmt->database_object_handle) == IS_OBJECT ? Z_OBJ(stmt->database_object_handle) : NULL;
#endif
	return owner != NULL && !(OBJ_FLAGS(owner) & IS_OBJ_FREE_CALLED) ? stmt->dbh : NULL;
}

// The entry of a connection's driver on this thread, or -1.
static int driver_entry(const pdo_driver_t *driver)
{
	if (driver == nb_driver) {
		return nb_driver_entry;
	}
	int e = -1;
	for (int i = 0; i < nb_pdo_count && e < 0; i++) {
		if (lower_eq(driver->driver_name, driver->driver_name_len, nb_entries[nb_pdo[i]].driver)) {
			e = nb_pdo[i];
		}
	}
	nb_driver = driver;
	nb_driver_entry = e;
	return e;
}

// The entry of the driver that a call of one of PDO's functions is for, or -1.
static int driver_of(const zend_execute_data *ex)
{
	if (nb_pdo_count == 0) {
		return -1;
	}
	if (Z_TYPE(ex->This) == IS_OBJECT) {
		const pdo_dbh_t *dbh = dbh_of(Z_OBJ(ex->This));
		if (dbh == NULL || dbh->driver != NULL) {
			return dbh == NULL ? -1 : driver_entry(dbh->driver);
		}
	}
	for (int i = 0; i < nb_pdo_count; i++) {   // a call that connects
		if (connects_with(ex, nb_entries[nb_pdo[i]].driver)) {
			return nb_pdo[i];
		}
	}
	return -1;
}

const void *nb_pdo_connection(zend_object *obj)
{
	return nb_pdo_count > 0 ? dbh_of(obj) : NULL;
}

int nb_pdo_entry(zend_object *obj)
{
	const pdo_dbh_t *dbh = nb_pdo_count > 0 ? dbh_of(obj) : NULL;
	return dbh != NULL && dbh->driver != NULL ? driver_entry(dbh->driver) : -1;
}

// The entry that a call of marked function f falls under on this thread, or -1.
static int entry_of(const zend_execute_data *ex, const nb_fn *f)
{
	int driver = __atomic_load_n(&f->pdo, __ATOMIC_RELAXED) ? driver_of(ex) : -1;
	if (driver >= 0) {
		return driver;
	}
	uint16_t e = __atomic_load_n(&f->own, __ATOMIC_RELAXED);
	if (e != NB_NONE && nb_on[e] != 0) {
		return e;
	}
	e = __atomic_load_n(&f->module, __ATOMIC_RELAXED);
	return e != NB_NONE && nb_on[e] != 0 ? e : -1;
}

// The flags of the entry that the call which is being made is under, and
// which one it is.
static int listed_under(int *entry)
{
	*entry = -1;
	if (!nb_any || tsrm_get_ls_cache() == NULL || EG(active_fiber) == NULL) {
		return 0;
	}
	int freeing = nb_freeing();
	if (freeing != 0) {
		return freeing;
	}
	const zend_execute_data *ex = EG(current_execute_data);
	if (ex == NULL || ex->func == NULL || ex->func->type != ZEND_INTERNAL_FUNCTION) {
		return 0;
	}
	// A function that no extension declared is a trampoline made for one
	// call, and its reserved pointers are its maker's: FFI keeps the C
	// function's type and address there.
	if (ex->func->internal_function.module == NULL) {
		return 0;
	}
	const nb_fn *f = ex->func->internal_function.reserved[nb_slot];
	int e;
	if (f == NULL || (e = entry_of(ex, f)) < 0 || cairo_hook_held()) {
		return 0;
	}
	// A call that came in past the gate (a copy of the function made before
	// it was wrapped) blocks as usual.
	if (nb_gates[e].places > 0 && inside(&nb_gates[e], EG(active_fiber)) < 0) {
		return 0;
	}
	if ((nb_on[e] & NB_EACH) && !nb_each_inside(nb_each_key(ex, __atomic_load_n(&f->pdo, __ATOMIC_RELAXED)))) {
		return 0;
	}
	*entry = e;
	return nb_flags_of(e);
}

int nb_listed(void)
{
	int entry;
	return nb_listed_under(&entry);
}

int nb_listed_under(int *entry)
{
	int flags = listed_under(entry);
	if (flags & NB_SLEEPS) {
		*entry = -1;
		return 0;
	}
	return flags;
}

int nb_listed_sleep(void)
{
	int entry;
	return listed_under(&entry);
}

// ---- turns ----

static zend_function *turns_method(zend_function **cache, const char *name, size_t len)
{
	if (*cache == NULL) {
		OWN_STR(cls);
		str_set_lit(&cls, "Cairo\\Internal\\Turns");
		zend_class_entry *ce = zend_lookup_class(str_of(&cls));
		*cache = ce == NULL ? NULL : zend_hash_str_find_ptr(&ce->function_table, name, len);
	}
	return *cache;
}

// Parks the fiber at a gate until a fiber inside has left. False with an
// exception thrown: the context ended, and the call is not made.
bool nb_gate_wait(zend_long gate)
{
	zend_function *fn = turns_method(&turn_wait_fn, ZEND_STRL("wait"));
	if (EG(exception) != NULL) {
		return false;
	}
	if (fn == NULL) {
		// Entering now would put one fiber too many inside the library.
		zend_throw_error(NULL, "cairo: no way to wait for a turn in an extension that takes turns");
		return false;
	}
	OWN_ARGS(args, 1);
	OWN_VAL(ret);
	ZVAL_LONG(arg(args, 0), gate);
	return own_call_known(fn, NULL, args, &ret);
}

// Wakes the first fiber at a gate. The call that just returned may have
// thrown: that is kept aside meanwhile.
void nb_gate_next(zend_long gate)
{
	zend_function *fn = turns_method(&turn_next_fn, ZEND_STRL("next"));
	if (fn == NULL) {
		return;
	}
	cairo_pending pending = cairo_pending_aside();
	OWN_ARGS(args, 1);
	OWN_VAL(ret);
	ZVAL_LONG(arg(args, 0), gate);
	own_call_known(fn, NULL, args, &ret);
	val_drop(&ret);
	cairo_pending_back(pending);
}

int nb_flags_of(int e)
{
	return !nb_any || (nb_entries[e].sqlite && nb_sqlite_shares()) ? 0 : nb_on[e];
}

bool nb_gated(int e)
{
	return nb_any && nb_gates[e].places > 0;
}

// A classic request runs on the thread's own stack, beside the fibers of
// its async() tasks: it takes its place as one of them.
zend_fiber *nb_running_fiber(void)
{
	return EG(active_fiber) != NULL ? EG(active_fiber) : NB_STACK;
}

// Whether a function is Cairo's own PHP code: its file is beside the one
// of Turns, where the engine wrote every file of the runtime.
static bool own_code(const zend_function *fn)
{
	const zend_function *turns = turns_method(&turn_wait_fn, ZEND_STRL("wait"));
	const zend_string *file = fn->op_array.filename, *mine = turns != NULL ? turns->op_array.filename : NULL;
	if (file == NULL || mine == NULL) {
		return false;
	}
	const char *slash = zend_memrchr(ZSTR_VAL(mine), '/', ZSTR_LEN(mine));
	size_t dir = slash != NULL ? (size_t)(slash - ZSTR_VAL(mine)) + 1 : 0;
	return ZSTR_LEN(file) > dir && memcmp(ZSTR_VAL(file), ZSTR_VAL(mine), dir) == 0
		&& memchr(ZSTR_VAL(file) + dir, '/', ZSTR_LEN(file) - dir) == NULL;
}

// Whether a fiber that is inside an extension since frame, and suspended,
// is in PHP code of the app's that the extension called from there (a
// callback: a consumer's handler, a user function of SQLite). The library
// waits for that code, and what that code waits for may be a call that
// waits at the gate for the library. A wait of the library's own has only
// Cairo's code above the frame.
bool nb_calls_back(const zend_fiber *fiber, const zend_execute_data *frame)
{
	if (fiber == NB_STACK) {
		// The thread's own stack blocks in the library's waits. A fiber runs
		// under it only when PHP code there runs the scheduler's loop.
		return EG(active_fiber) != NULL;
	}
	if (fiber == NULL || fiber->context.status != ZEND_FIBER_STATUS_SUSPENDED) {
		return false;
	}
	bool app = false;
	const zend_execute_data *ex = fiber->execute_data;
	for (; ex != NULL && ex != frame; ex = ex->prev_execute_data) {
		app = app || (ex->func != NULL && ZEND_USER_CODE(ex->func->type) && !own_code(ex->func));
	}
	return app && ex == frame;
}

// Whether every fiber inside gate g is calling PHP back.
static bool all_call_back(const nb_gate *g)
{
	for (uint32_t i = 0; i < list_count(&g->in); i++) {
		if (!nb_calls_back(list_at(&g->in, i).fiber, list_at(&g->in, i).frame)) {
			return false;
		}
	}
	return list_count(&g->in) > 0;
}

// False with an exception thrown: the context ended at the gate. False
// with none: the fibers inside are calling PHP back, so the call is made
// past the gate, where its waits block the thread as they do unlisted.
// Waiting for a turn there would wait for the code that waits for this
// call.
bool nb_enter(int e)
{
	zend_fiber *fiber = nb_running_fiber();
	nb_gate *g = &nb_gates[e];
	int me = inside(g, fiber);
	while (me < 0 && list_count(&g->in) >= g->places) {
		if (all_call_back(g)) {
			return false;
		}
		g->waiting++;
		bool turn = nb_gate_wait(e);
		g->waiting--;
		if (!turn) {
			return false;
		}
	}
	if (me < 0) {
		me = (int)list_count(&g->in);
		list_push(&g->in, ((nb_inside){.fiber = fiber, .frame = EG(current_execute_data)}));
	}
	list_at(&g->in, me).depth++;
	return true;
}

void nb_leave(int e)
{
	nb_gate *g = &nb_gates[e];
	int me = inside(g, nb_running_fiber());
	if (me < 0 || --list_at(&g->in, me).depth > 0) {
		return;
	}
	list_take(&g->in, me);
	if (g->waiting > 0) {
		nb_gate_next(e);
	}
}

// The handler of every function of an extension with a gate, or with one
// for each connection.
static ZEND_NAMED_FUNCTION(nb_turn)
{
	const nb_fn *f = execute_data->func->internal_function.reserved[nb_slot];
	int e;
	// Not at a gate in a destructor that the collector runs, which can wait
	// for no turn: the call is made past it, as the collector frees an object.
	if (!nb_any || (e = entry_of(execute_data, f)) < 0 || cairo_hook_held()) {
		f->orig(INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	if (nb_on[e] & NB_EACH) {
		bool pdo = __atomic_load_n(&f->pdo, __ATOMIC_RELAXED);
		// Several objects on one connection are tied to it (nonblock_roots.c).
		// Not where PHP code speaks the protocol on a socket, and not PDO's,
		// which says itself whose a statement is: one object is one connection.
		bool tied = !pdo && !(nb_on[e] & NB_RAW);
		if (tied) {
			nb_root_born(execute_data);
		}
		const void *conn = nb_each_key(execute_data, pdo);
		int in = conn != NULL ? nb_each_enter(conn) : NB_EACH_PAST;
		if (in != NB_EACH_ENDED) {
			f->orig(INTERNAL_FUNCTION_PARAM_PASSTHRU);
			if (tied) {
				nb_root_made(execute_data, return_value, conn);
			}
		}
		if (in == NB_EACH_IN) {
			nb_each_leave(conn);
		}
		return;
	}
	if (nb_gates[e].places == 0) {
		f->orig(INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	if (nb_enter(e)) {
		f->orig(INTERNAL_FUNCTION_PARAM_PASSTHRU);
		nb_leave(e);
	} else if (EG(exception) == NULL) {
		f->orig(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	}
}

// ---- marking the functions of an entry (under nb_mu) ----

// Other threads call fn meanwhile: its mark is whole before they can see
// it, and the wrapper stands in only once the mark has the handler. No
// memory for a mark ends the process, as it always has: unmarked, the
// function would pass no gate while other fibers are inside its extension.
static void mark(zend_function *fn, int entry, nb_kind kind, bool wrap)
{
	if (fn->type != ZEND_INTERNAL_FUNCTION) {
		return;
	}
	nb_fn *f = fn->internal_function.reserved[nb_slot];
	bool is_new = f == NULL;
	if (is_new) {
		OWN_LIBC_ONE(nb_fn, made);
		if (!libc_one(made)) {
			fputs("cairo: no memory for the mark of a listed function\n", stderr);
			abort();
		}
		libc_at(made).own = libc_at(made).module = NB_NONE;
		libc_move(libc_at(made).next, marks);
		libc_keep(marks, made);
		f = libc_in(marks);
	}
	if (kind == NB_DRIVER) {
		__atomic_store_n(&f->pdo, true, __ATOMIC_RELAXED);
	} else {
		__atomic_store_n(kind == NB_OWN ? &f->own : &f->module, (uint16_t)entry, __ATOMIC_RELAXED);
	}
	if (is_new) {
		__atomic_store_n(&fn->internal_function.reserved[nb_slot], f, __ATOMIC_RELEASE);
		if (fn->common.scope != NULL) {
			__atomic_store_n(&nb_methods, true, __ATOMIC_RELEASE);
		}
	}
	if (wrap && f->orig == NULL && fn->internal_function.handler != nb_turn) {
		f->orig = fn->internal_function.handler;
		__atomic_store_n(&fn->internal_function.handler, nb_turn, __ATOMIC_RELEASE);
	}
}

static void mark_module(const zend_module_entry *m, int entry, nb_kind kind, bool wrap)
{
	zend_function *fn;
	EACH_PTR(CG(function_table), fn) {
		if (fn->type == ZEND_INTERNAL_FUNCTION && fn->internal_function.module == m) {
			mark(fn, entry, kind, wrap);
		}
	}
	// The classes of extensions: an app's class has copies of the methods
	// it inherits, which each thread marks for itself (mark_copies()).
	zend_class_entry *ce;
	EACH_PTR(CG(class_table), ce) {
		if (ce->type != ZEND_INTERNAL_CLASS) {
			continue;
		}
		EACH_PTR(&ce->function_table, fn) {
			if (fn->type == ZEND_INTERNAL_FUNCTION && fn->internal_function.module == m) {
				mark(fn, entry, kind, wrap);
			}
		}
	}
	nb_free_mark(m, kind == NB_MODULE ? entry : NB_BY_DRIVER);
}

// Marks what entry names (rest: "" for the whole extension m, else a
// function or class::method, lower case). False when there is no such
// function.
static bool mark_entry(const zend_module_entry *m, const char *rest, int entry, bool wrap)
{
	if (*rest == '\0') {
		mark_module(m, entry, NB_MODULE, wrap);
		return true;
	}
	const char *sep = strstr(rest, "::");
	HashTable *table = CG(function_table);
	if (sep != NULL) {
		zend_class_entry *ce = zend_hash_str_find_ptr(CG(class_table), rest, (size_t)(sep - rest));
		if (ce == NULL || ce->type != ZEND_INTERNAL_CLASS) {
			return false;
		}
		table = &ce->function_table;
		rest = sep + 2;
	}
	zend_function *fn = zend_hash_str_find_ptr(table, rest, strlen(rest));
	if (fn == NULL || fn->type != ZEND_INTERNAL_FUNCTION || fn->internal_function.module != m) {
		return false;
	}
	mark(fn, entry, NB_OWN, wrap);
	return true;
}

// The index of entry name (lower case) of the process, which is made and
// its functions marked when it is new, and wrapped when wrap asks for the
// first time. -1: not an extension that is loaded, no such function, or
// the table is full.
static int entry_index(const char *name, bool wrap)
{
	const char *colon = strchr(name, ':');
	size_t mn = colon != NULL ? (size_t)(colon - name) : strlen(name);
	const zend_module_entry *m = zend_hash_str_find_ptr(&module_registry, name, mn);
	if (m == NULL) {
		return -1;
	}
	const char *rest = colon != NULL ? colon + 1 : "";
	bool pdo = mn == 3 && memcmp(name, "pdo", 3) == 0 && *rest != '\0';
	int found = -1;
	pthread_mutex_lock(&nb_mu);
	for (int i = 0; i < nb_entry_count; i++) {
		if (strcmp(nb_entries[i].name, name) == 0) {
			found = i;
			break;
		}
	}
	if (found < 0 && nb_entry_count < NB_MAX && strlen(name) < sizeof(nb_entries[0].name)
		&& (!pdo || strlen(rest) < sizeof(nb_entries[0].driver))) {
		nb_entry *e = &nb_entries[nb_entry_count];
		memset(e, 0, sizeof(*e));
		snprintf(e->name, sizeof(e->name), "%s", name);
		e->sqlite = strcmp(name, "pdo:sqlite") == 0 || (mn == 7 && memcmp(name, "sqlite3", 7) == 0);
		if (pdo) {
			snprintf(e->driver, sizeof(e->driver), "%s", rest);
			mark_module(m, nb_entry_count, NB_DRIVER, false);
			found = nb_entry_count++;
		} else if (mark_entry(m, rest, nb_entry_count, false)) {
			found = nb_entry_count++;
		}
	}
	if (found >= 0 && wrap && !nb_entries[found].wrapped) {
		nb_entries[found].wrapped = true;
		if (pdo) {
			mark_module(m, found, NB_DRIVER, true);
		} else {
			mark_entry(m, rest, found, true);
		}
	}
	pthread_mutex_unlock(&nb_mu);
	return found;
}

// ---- the copies of marked methods in the classes of an app ----

// Gives fn, a class's copy of the method it inherits under key, the mark
// and the handler of the method itself.
static void mark_copy(zend_function *fn, zend_string *key)
{
	const zend_function *of = zend_hash_find_ptr(&fn->common.scope->function_table, key);
	if (of == NULL || of == fn || of->type != ZEND_INTERNAL_FUNCTION) {
		return;
	}
	nb_fn *f = __atomic_load_n(&of->internal_function.reserved[nb_slot], __ATOMIC_ACQUIRE);
	if (f == NULL) {
		return;
	}
	__atomic_store_n(&fn->internal_function.reserved[nb_slot], f, __ATOMIC_RELEASE);
	zif_handler orig = __atomic_load_n(&f->orig, __ATOMIC_ACQUIRE);
	if (orig != NULL && fn->internal_function.handler == orig) {
		__atomic_store_n(&fn->internal_function.handler, nb_turn, __ATOMIC_RELEASE);
	}
}

// A class of an app that extends a class of an extension has its own copy
// of each method it inherits, made when PHP linked the class: before the
// method was marked, for a class that server.php loads or that opcache has
// kept. Such a copy passed no gate and its waits blocked. Each thread goes
// through the classes it has when it first takes its list; a class linked
// later copies the marked method. A copy that opcache keeps is every
// thread's: all write the same there, as they do to the method itself.
// The same goes for how such a class makes its objects (nb_free_copy()).
static void mark_copies(void)
{
	static __thread bool done;   // of the thread, not of its PHP request: nothing here points into one
	if (done) {
		return;
	}
	done = true;
	bool write_protected = zend_ini_long(ZEND_STRL("opcache.protect_memory"), 0) != 0;
	zend_class_entry *ce;
	pthread_mutex_lock(&nb_mu);
	EACH_PTR(EG(class_table), ce) {
		if (ce->type != ZEND_USER_CLASS || !(ce->ce_flags & ZEND_ACC_LINKED)
			|| ((ce->ce_flags & ZEND_ACC_IMMUTABLE) && write_protected)) {
			continue;
		}
		nb_free_copy(ce);
		zend_string *key;
		zend_function *fn;
		EACH_STR_KEY_PTR(&ce->function_table, key, fn) {
			if (fn->type == ZEND_INTERNAL_FUNCTION && key != NULL && fn->common.scope != NULL
				&& fn->common.scope != ce && fn->internal_function.module != NULL) {
				mark_copy(fn, key);
			}
		}
	}
	pthread_mutex_unlock(&nb_mu);
}

// Gives entry e of this thread a gate of so many places, or none for 0.
// The places are the request's memory, as the fibers in them are.
static void gate(int e, zend_long places)
{
	nb_gate *g = &nb_gates[e];
	list_drop(&g->in);
	g->places = 0;
	g->waiting = 0;
	if (places > 0) {
		list_reserve(&g->in, (size_t)places);
		g->places = (uint16_t)places;
	}
}

// Whether a fiber of the thread is inside a call that has a gate, or waits for one.
static bool gates_in_use(void)
{
	for (int e = 0; e < NB_MAX; e++) {
		if (list_count(&nb_gates[e].in) > 0 || nb_gates[e].waiting > 0) {
			return true;
		}
	}
	return nb_each_in_use();
}

// cairo_nonblocking(array $entries, float $watch): int
// The thread's list: entries is name => flags (NB_*), a name being "ext",
// "ext:function", "ext:Class::method" or "pdo:driver". A concurrent entry
// has above its flags (from the ninth bit on) how many fibers it lets in
// at once, 0 for any number. Names of extensions that are not loaded are
// left out; the number of entries kept is returned. watch is
// App::detectBlocking()'s threshold in seconds. Once in a PHP request, which
// can be all of the thread's: a later call changes nothing and returns 0,
// because fibers wait at the gates of the list that is there. But a program
// (`cairo run`) sets its list as it goes (Cairo\Config), on its own thread:
// its call counts while no fiber is at a gate or in a listed call that has
// one, and is -1, with nothing changed, otherwise.
PHP_FUNCTION(cairo_nonblocking)
{
	HashTable *entries;
	double watch = 0;
	ZEND_PARSE_PARAMETERS_START(1, 2)
		Z_PARAM_ARRAY_HT(entries)
		Z_PARAM_OPTIONAL
		Z_PARAM_DOUBLE(watch)
	ZEND_PARSE_PARAMETERS_END();
	if (nb_settled) {
		if (!cairo_program_runs()) {
			RETURN_LONG(0);
		}
		if (gates_in_use()) {
			RETURN_LONG(-1);
		}
	}
	nb_settled = true;
	memset(nb_on, 0, sizeof(nb_on));
	for (int e = 0; e < NB_MAX; e++) {
		gate(e, 0);
	}
	nb_pdo_count = 0;
	nb_driver = NULL;
	nb_any = false;
	nb_watch_ns = watch > 0 && watch < 1e6 ? (int64_t)(watch * 1e9) : 0;
	zend_long kept = 0;
	zend_string *key;
	zval *v;
	EACH_STR_KEY_VAL(entries, key, v) {
		if (key == NULL || Z_TYPE_P(v) != IS_LONG || ZSTR_LEN(key) == 0 || ZSTR_LEN(key) >= sizeof(nb_entries[0].name)) {
			continue;
		}
		zend_long flags = Z_LVAL_P(v) & 0xff, places = Z_LVAL_P(v) >> 8;
		if (!(flags & (NB_CONCURRENT | NB_TURNS | NB_EACH)) || flags > 63 || places < 0 || places > NB_PLACES) {
			continue;
		}
		if (flags & NB_TURNS) {
			places = 1;
		}
		if (flags & NB_EACH) {
			places = 0;   // its gates are its connections'
		}
		char name[sizeof(nb_entries[0].name)];
		zend_str_tolower_copy(name, ZSTR_VAL(key), ZSTR_LEN(key));
		int e = entry_index(name, places > 0 || (flags & NB_EACH));
		if (e < 0) {
			continue;
		}
		nb_on[e] = (uint8_t)flags;
		gate(e, places);
		if (nb_entries[e].driver[0] != '\0' && nb_pdo_count < (int)sizeof(nb_pdo)) {
			nb_pdo[nb_pdo_count++] = (uint8_t)e;
		}
		kept++;
	}
	nb_any = kept > 0;
	if (__atomic_load_n(&nb_methods, __ATOMIC_ACQUIRE)) {
		mark_copies();
	}
	RETURN_LONG(kept);
}

// ---- App::detectBlocking(): the function whose call held the thread ----

int64_t nb_watch_begin(void)
{
	if (nb_watch_ns == 0 || tsrm_get_ls_cache() == NULL || EG(active_fiber) == NULL) {
		return 0;
	}
	const zend_execute_data *ex = EG(current_execute_data);
	if (ex == NULL || ex->func == NULL || ex->func->type != ZEND_INTERNAL_FUNCTION || ex->func->internal_function.module == NULL) {
		return 0;
	}
	return cairo_mono_ns();
}

// What runs, by its name for a report, and the extension it is of. A wait
// of a listed extension need not be inside one of its functions: an object's
// free handler runs from wherever the last reference went, which is PHP code
// of the app, a file's own code (no name) or no code at all (the request's
// end). Such code has no extension: "".
static const char *running(char *name, size_t size)
{
	const zend_execute_data *ex = EG(current_execute_data);
	const zend_function *fn = ex != NULL ? ex->func : NULL;
	if (fn == NULL || fn->common.function_name == NULL) {
		snprintf(name, size, "(no function)");
	} else if (fn->common.scope != NULL) {
		snprintf(name, size, "%s::%s", ZSTR_VAL(fn->common.scope->name), ZSTR_VAL(fn->common.function_name));
	} else {
		snprintf(name, size, "%s", ZSTR_VAL(fn->common.function_name));
	}
	bool of_extension = fn != NULL && fn->type == ZEND_INTERNAL_FUNCTION && fn->internal_function.module != NULL;
	return of_extension ? fn->internal_function.module->name : "";
}

void nb_watch_end(int64_t began, const char *call)
{
	int64_t ns = cairo_mono_ns() - began;
	if (ns < nb_watch_ns) {
		return;
	}
	int saved = errno;
	char name[160];
	const char *extension = running(name, sizeof(name));
	goNonblockBlocked(for_go(extension), name, for_go(call), (long)(ns / 1000000));
	errno = saved;
}

void nb_report_shared(void)
{
	int saved = errno;
	char name[160];
	const char *extension = running(name, sizeof(name));
	goNonblockShared(for_go(extension), name);
	errno = saved;
}

// ---- the extension ----

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_nonblocking, 0, 0, 1)
	ZEND_ARG_INFO(0, entries)
	ZEND_ARG_INFO(0, watch)
ZEND_END_ARG_INFO()

static const zend_function_entry nb_functions[] = {
	PHP_FE(cairo_nonblocking, arginfo_cairo_nonblocking)
	PHP_FE_END
};

static void nb_startup(void)
{
	nb_slot = cairo_reserved_pointer();
	nb_free_startup();
	nb_sqlite_startup();
}

// The fibers that still waited never run again and their stacks are freed
// (the stacks_freed of a cairo_extension): what was on them is forgotten.
static void nb_stacks_freed(void)
{
	nb_free_stacks_freed();
	nb_wait_stacks_freed();
}

// The request shuts down and no fiber is left to take turns: the gates'
// places are freed, and a listed call from here on passes none.
static void nb_request_shutdown(void)
{
	if (CG(unclean_shutdown)) {
		return;
	}
	for (int e = 0; e < NB_MAX; e++) {
		gate(e, 0);
	}
	nb_each_shutdown();
	nb_roots_shutdown();
}

// The request's memory goes with it: its fibers, and Turns' methods. What
// the thread calls from here on (its shutdown) is never listed.
static void nb_request_end(void)
{
	nb_settled = nb_any = false;
	nb_watch_ns = 0;
	memset(nb_on, 0, sizeof(nb_on));
	nb_pdo_count = 0;
	nb_driver = NULL;
	nb_free_stacks_freed();   // of the fibers that waited since the shutdown
	nb_wait_request_end();
}

const cairo_extension cairo_nonblock = {
	.startup = nb_startup,
	.request_end = nb_request_end,
	.request_shutdown = nb_request_shutdown,
	.stacks_freed = nb_stacks_freed,
	.functions = nb_functions,
};
