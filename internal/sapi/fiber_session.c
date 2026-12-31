// PHP's session where a thread's requests run side by side (fiber mode).
// PHP has one for the thread: the session module's globals, the settings
// that go with them (session_name() and session_set_cookie_params() change
// php.ini's), $_SESSION and the constant SID. A request that uses any of it
// has all of it to itself: at a switch to a fiber of another request the
// whole is exchanged with what the other one left, or with what a request
// starts with (base). Every step of an exchange swaps two places, so
// nothing is copied, counted or freed inside a switch, and PHP's own code,
// the save handlers of other extensions included, finds everything where it
// left it.
//
// A session function can wait: for the lock of the visitor's session file,
// for Redis, for a save handler of the app's. So the state stays with the
// fibers of its request (with_fibers, extension.h), and while one of them
// is inside such a function another one's call is refused: it would find
// the module in the middle of something.
//
// A session is written by Session::save(), before the answer goes and as
// the request ends. What is let go of here was not: it is closed without
// writing, which gives its lock back.
#include <php.h>
#include <zend_constants.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>
#include <zend_ini.h>
#include <ext/session/php_session.h>
#include <ext/spl/spl_exceptions.h>
#include <fcntl.h>
#include <unistd.h>
#include "fiber_request.h"
#include "fiber_session.h"
#include "pending.h"
#include "switch_guard.h"
#include "own.h"

#define SETTINGS_MAX 48   // the module has 32 in PHP 8.6; more stop the start

// What the entry of a setting holds. PHP has orig_value name the string of
// value itself, with one count for both, after a change that was refused:
// so before owns a count only where it is another string.
typedef struct setting {
	zend_string *value;
	zend_string *before;
	uint8_t modifiable, orig_modifiable;
	bool modified;
} setting;

typedef struct session_state session_state;
LIBC_SLOT(session_state, session_slot);
struct session_state {
	session_slot next;
	session_state *prev;   // borrowed; NULL: the first of its list
	php_ps_globals ps;
	setting settings[SETTINGS_MAX];
	zval vars;             // $_SESSION
	zval sid;              // the constant SID, where the thread has one
	const zend_fiber_context *inside;
	bool ends;
};

static const zend_module_entry *session;
static zend_result (*begins)(INIT_FUNC_ARGS);   // the module's own start of a PHP request
static zend_string *vars_name;

static __thread bool on;
static __thread php_ps_globals *ps;   // the thread's, whoever has them now
static __thread php_ps_globals base;  // of a request that used no session
static __thread setting base_settings[SETTINGS_MAX];
static __thread zend_ini_entry *entries[SETTINGS_MAX];
static __thread uint32_t entry_count;
static __thread session_slot live;    // of the requests in flight
static __thread session_slot over;    // to be freed, once no switch is under way
REQUEST_PTR(session_state *, here);   // the one that is in place

// Of the request in place, and exchanged with the rest.
static __thread const zend_fiber_context *inside;   // the fiber that is in a session function
static __thread bool ends;                          // Session::began() was told

static void settings_share(setting *to, const setting *from)
{
	for (uint32_t i = 0; i < entry_count; i++) {
		to[i] = from[i];
		to[i].value = to[i].before = NULL;
		if (from[i].value != NULL) {
			str_share(&to[i].value, from[i].value);
		}
		if (from[i].before == from[i].value) {
			to[i].before = to[i].value;
		} else if (from[i].before != NULL) {
			str_share(&to[i].before, from[i].before);
		}
	}
}

static void settings_drop(setting *of)
{
	for (uint32_t i = 0; i < entry_count; i++) {
		if (of[i].before == of[i].value) {
			of[i].before = NULL;
		}
		str_drop(&of[i].before);
		str_drop(&of[i].value);
	}
}

static void settings_exchange(setting *with)
{
	for (uint32_t i = 0; i < entry_count; i++) {
		zend_ini_entry *e = entries[i];
		setting was = {e->value, e->orig_value, e->modifiable, e->orig_modifiable, e->modified};
		e->value = with[i].value;
		e->orig_value = with[i].before;
		e->modifiable = with[i].modifiable;
		e->orig_modifiable = with[i].orig_modifiable;
		e->modified = with[i].modified;
		with[i] = was;
	}
}

static zval *vars(void)
{
	return zend_hash_find_known_hash(&EG(symbol_table), vars_name);
}

static void add_vars(void *unused)
{
	zval null;
	ZVAL_NULL(&null);
	zend_hash_add_new(&EG(symbol_table), vars_name, &null);
}

// The state in place goes to k, and k's comes in place.
static void exchange(session_state *k)
{
	php_ps_globals was = *ps;
	*ps = k->ps;
	k->ps = was;
#if PHP_VERSION_ID >= 80400
	// The generator of ids is the thread's: it leads into the struct itself.
	ps->random_state = was.random_state;
	ps->random = was.random;
	ps->random_seeded = was.random_seeded;
#endif
	settings_exchange(k->settings);
	zval *place = vars();
	if (UNEXPECTED(place == NULL) && Z_TYPE(k->vars) > IS_NULL) {
		cairo_switch_guarded(add_vars, NULL);   // the app unset it
		place = vars();
	}
	if (EXPECTED(place != NULL)) {
		val_swap(place, &k->vars);
	}
	zval *sid = zend_get_constant_str(ZEND_STRL("SID"));
	if (sid != NULL) {
		if (Z_ISUNDEF(k->sid)) {
			val_set_str_shared(&k->sid, ZSTR_EMPTY_ALLOC());
		}
		val_swap(sid, &k->sid);
	}
	const zend_fiber_context *in = inside;
	inside = k->inside;
	k->inside = in;
	bool told = ends;
	ends = k->ends;
	k->ends = told;
}

// k is what a request starts with.
static void fill(session_state *k)
{
	k->ps = base;
	settings_share(k->settings, base_settings);
	ZVAL_NULL(&k->vars);
	ZVAL_UNDEF(&k->sid);
}

// Closes a session without writing it, and without the app's code: the
// request that opened it is over, or nobody runs PHP code now.
static void close_quietly(php_ps_globals *of)
{
	of->session_status = php_session_none;
	of->mod_user_implemented = false;
	const ps_module *by = of->mod;
	if (by != NULL && strcmp(by->s_name, "user") == 0) {
		by = of->default_mod;   // what the class SessionHandler opened
	}
	if (by != NULL && of->mod_data != NULL) {
		by->s_close(&of->mod_data);
	}
}

// Lets go of what k holds. k is in no list and not in place, so a
// destructor, or a save handler that waits, disturbs nothing.
static void let_go(session_state *k)
{
	close_quietly(&k->ps);
	str_drop(&k->ps.id);
	str_drop(&k->ps.session_vars);
	val_drop(&k->ps.http_session_vars);
	zval *names = (zval *)&k->ps.mod_user_names;   // nine of them, a struct or a union by the version
	for (size_t i = 0; i < sizeof(k->ps.mod_user_names) / sizeof(zval); i++) {
		val_drop(&names[i]);
	}
#if PHP_VERSION_ID >= 80200 && PHP_VERSION_ID < 80600
	str_drop(&k->ps.mod_user_class_name);
#endif
#if PHP_VERSION_ID >= 80300
	str_drop(&k->ps.session_started_filename);
#endif
	val_drop(&k->vars);
	val_drop(&k->sid);
	settings_drop(k->settings);
	zend_object *thrown = EG(exception);
	if (thrown == NULL) {
		return;
	}
	if (zend_is_unwind_exit(thrown)) {
		zend_clear_exception();
		return;
	}
	EG(exception) = NULL;
	zend_exception_error(thrown, E_WARNING);   // takes the reference
}

// Takes k off its list and puts it into another.
static void unlink_state(session_state *k, session_slot *list, session_slot *to)
{
	session_slot *at = k->prev != NULL ? &k->prev->next : list;
	OWN_LIBC_ONE(session_state, out);
	libc_take(out, *at);
	libc_move(*at, k->next);
	if (libc_in(*at) != NULL) {
		libc_in(*at)->prev = k->prev;
	}
	libc_at(out).prev = NULL;
	if (libc_in(*to) != NULL) {
		libc_in(*to)->prev = &libc_at(out);
	}
	libc_move(libc_at(out).next, *to);
	libc_keep(*to, out);
}

static void sweep(void)
{
	while (libc_in(over) != NULL) {
		OWN_LIBC_ONE(session_state, out);
		libc_take(out, over);
		libc_move(over, libc_at(out).next);
		if (libc_in(over) != NULL) {
			libc_in(over)->prev = NULL;
		}
		let_go(&libc_at(out));
	}
}

// The state that is in place gets a struct that takes what a request
// starts with, for the switch away from it.
static bool stand_in(void)
{
	if (here != NULL) {
		return true;
	}
	OWN_LIBC_ONE(session_state, made);
	if (!libc_one(made)) {
		return false;
	}
	session_state *k = &libc_at(made);
	fill(k);
	if (libc_in(live) != NULL) {
		libc_in(live)->prev = k;
	}
	libc_move(k->next, live);
	libc_keep(live, made);
	here = libc_in(live);
	return true;
}

// The running request changed nothing: neither a session function nor
// ini_set() nor a write to $_SESSION.
static bool empty(void)
{
	if (!on) {
		return true;
	}
	if (here != NULL || inside != NULL || ends) {
		return false;
	}
#if PHP_VERSION_ID >= 80400
	base.random_state = ps->random_state;
	base.random = ps->random;
	base.random_seeded = ps->random_seeded;
#endif
	if (memcmp(ps, &base, sizeof(base)) != 0) {
		return false;
	}
	const zval *place = vars();
	return place == NULL || Z_TYPE_P(place) <= IS_NULL;
}

static void *take(void)
{
	if (!stand_in()) {
		// No memory, and no session either: a session function makes the
		// struct before it begins. The request loses its settings, and
		// what it kept in $_SESSION goes with the PHP request.
		session_state lost = {0};
		fill(&lost);
		exchange(&lost);
		settings_drop(lost.settings);
		return NULL;
	}
	session_state *k = here;
	exchange(k);
	here = NULL;
	return k;
}

static void give(void *state)
{
	if (here != NULL) {
		unlink_state(take(), &live, &over);
	}
	here = state;
	exchange(here);
}

static void drop(void *state)
{
	unlink_state(state, &live, &over);
}

static const cairo_request_keeps keeps = {
	.empty = empty,
	.take = take,
	.give = give,
	.drop = drop,
	.sweep = sweep,
	.with_fibers = true,
};

bool cairo_fiber_session_busy(void)
{
	return inside != NULL && inside != EG(current_fiber_context);
}

bool cairo_fiber_session_handled(void)
{
	return ps->mod != base.mod;
}

// One of PHP's session functions, for one fiber of a request at a time.
static void alone(zif_handler original, INTERNAL_FUNCTION_PARAMETERS)
{
	if (!on) {
		original(INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	if (cairo_fiber_session_busy()) {
		zend_throw_exception(spl_ce_RuntimeException, "Another task of this request is in the middle of one of PHP's session functions, and a request has one session. Use the session from one task at a time", 0);
		RETURN_THROWS();
	}
	if (!stand_in()) {
		zend_throw_error(NULL, "No memory for the session of this request");
		RETURN_THROWS();
	}
	cairo_request_superglobals();   // the module looks for the visitor's session in them
	if (EG(exception) != NULL) {
		RETURN_THROWS();
	}
	const zend_fiber_context *was = inside;
	inside = EG(current_fiber_context);
	zend_try {
		original(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	} zend_catch {
		inside = was;   // the app's shutdown functions may write the session
		zend_bailout();
	} zend_end_try();
	inside = was;
}

// Every function of the module but the two that only read, on one line each.
#define SESSION_FUNCTIONS(F) \
	F(session_abort) \
	F(session_cache_expire) \
	F(session_cache_limiter) \
	F(session_commit) \
	F(session_create_id) \
	F(session_decode) \
	F(session_destroy) \
	F(session_encode) \
	F(session_gc) \
	F(session_id) \
	F(session_module_name) \
	F(session_name) \
	F(session_regenerate_id) \
	F(session_register_shutdown) \
	F(session_reset) \
	F(session_save_path) \
	F(session_set_cookie_params) \
	F(session_set_save_handler) \
	F(session_start) \
	F(session_unset) \
	F(session_write_close)

#define AT(name) AT_##name,
enum { SESSION_FUNCTIONS(AT) FUNCTIONS };
static zif_handler originals[FUNCTIONS];

#define WRAPPER(name) \
	static ZEND_NAMED_FUNCTION(alone_##name) { alone(originals[AT_##name], INTERNAL_FUNCTION_PARAM_PASSTHRU); }
SESSION_FUNCTIONS(WRAPPER)

#define ENTRY(name) {#name, alone_##name},
static const struct {
	const char *name;
	zif_handler handler;
} wrappers[FUNCTIONS] = {SESSION_FUNCTIONS(ENTRY)};

// The session that just began, in a request that cannot have one, is
// closed as session_abort() closes it.
static void abort_session(void)
{
	if (EG(exception) != NULL && zend_is_unwind_exit(EG(exception))) {
		close_quietly(ps);
		return;
	}
	const zend_fiber_context *was = inside;
	inside = EG(current_fiber_context);
	cairo_pending p = cairo_pending_aside();
	if (ps->mod_data != NULL || ps->mod_user_implemented) {
		ps->mod->s_close(&ps->mod_data);
	}
	ps->session_status = php_session_none;
	cairo_pending_back(p);
	inside = was;
}

void cairo_fiber_session_unlocked(int fd)
{
	const zend_execute_data *ex = EG(current_execute_data);
	if (!on || ex == NULL || ex->func == NULL || ex->func->type != ZEND_INTERNAL_FUNCTION || ex->func->internal_function.module != session) {
		return;   // a lock of the app's own, which is told that it has none
	}
	int none = open("/dev/null", O_RDWR | O_CLOEXEC);
	if (none >= 0) {
		dup3(none, fd, O_CLOEXEC);
		close(none);
	}
}

void cairo_fiber_session_started(bool opened)
{
	if (!on || opened || ps->session_status != php_session_active || cairo_fiber_session_busy()) {
		return;
	}
	// The wait for the session's lock ends with the request, and PHP takes
	// that for a session that is empty: one that was not started must not be
	// written. And a task can come back from that wait after its request.
	if (EG(exception) != NULL || !cairo_request_begun()) {
		abort_session();
		if (EG(exception) == NULL) {
			zend_throw_error(NULL, "session_start(): the request has ended");
		}
		return;
	}
	if (!ends) {
		ends = true;
		OWN_VAL(ret);
		own_call_no_args("Cairo\\Internal\\Session::began", &ret);
	}
}

// What a request starts with: what the thread has set by now, with the
// session module as it is when a PHP request begins, and without a save
// handler of PHP's (request_state.c keeps that one and sets it for each
// session).
static void make_base(void)
{
	setting now[SETTINGS_MAX];
	for (uint32_t i = 0; i < entry_count; i++) {
		const zend_ini_entry *e = entries[i];
		now[i] = (setting){e->value, e->orig_value, e->modifiable, e->orig_modifiable, e->modified};
		if (e->modified && e->value != NULL && zend_string_equals_literal(e->value, "user")
			&& zend_string_equals_literal(e->name, "session.save_handler")) {
			now[i] = (setting){.value = e->orig_value, .modifiable = e->orig_modifiable};
		}
	}
	settings_share(base_settings, now);
	php_ps_globals was = *ps;
	settings_exchange(base_settings);
	ps->auto_start = false;
	zval *names = (zval *)&ps->mod_user_names;
	for (size_t i = 0; i < sizeof(ps->mod_user_names) / sizeof(zval); i++) {
		ZVAL_UNDEF(&names[i]);
	}
#if PHP_VERSION_ID >= 80200 && PHP_VERSION_ID < 80600
	ps->mod_user_class_name = NULL;
#endif
	ps->mod_user_implemented = false;
	begins(session->type, session->module_number);
	base = *ps;
	base.auto_start = was.auto_start;
	*ps = was;
	settings_exchange(base_settings);
}

void cairo_fiber_session_on(void)
{
	if (on || session == NULL) {
		return;
	}
	ps = TSRMG_BULK(*session->globals_id_ptr, php_ps_globals *);
	entry_count = 0;
	zend_ini_entry *entry;
	EACH_PTR(EG(ini_directives), entry) {
		if (entry->module_number == session->module_number && entry_count < SETTINGS_MAX) {
			entries[entry_count++] = entry;
		}
	}
	make_base();
	if (vars() == NULL) {
		add_vars(NULL);
	}
	on = true;
	if (cairo_program_runs()) {
		return;   // what is in place is the program's, and stays with it
	}
	if (!empty()) {
		void *left = take();   // server.php's: no visitor's
		if (left != NULL) {
			drop(left);
		}
	}
	sweep();
}

// The PHP request of the thread is over. What is in place stays where it
// is after a fatal error: it is the request's that the error ended, and the
// module writes its session, as under PHP-FPM. Every other session is
// closed, also then: the file of one that was left open would be locked
// for as long as the process lives.
static void session_shutdown(void)
{
	if (!on) {
		return;
	}
	bool clean = !CG(unclean_shutdown);
	if (here != NULL && clean) {
		take();
	}
	request_forget(here);
	inside = NULL;
	ends = false;
	while (libc_in(live) != NULL) {
		unlink_state(libc_in(live), &live, &over);
	}
	if (clean) {
		sweep();
	}
	while (libc_in(over) != NULL) {
		OWN_LIBC_ONE(session_state, out);
		libc_take(out, over);
		libc_move(over, libc_at(out).next);
		close_quietly(&libc_at(out).ps);
		settings_drop(libc_at(out).settings);
	}
	settings_drop(base_settings);
	// PHP takes back the settings that its list names, and a request that
	// restored one took it off the list for all.
	for (uint32_t i = 0; i < entry_count; i++) {
		if (entries[i]->modified && EG(modified_ini_directives) != NULL) {
			zend_hash_add_ptr(EG(modified_ini_directives), entries[i]->name, entries[i]);
		}
	}
	on = false;
}

static void session_startup(void)
{
	session = zend_hash_str_find_ptr(&module_registry, ZEND_STRL("session"));
	if (session == NULL || session->globals_id_ptr == NULL || session->request_startup_func == NULL) {
		session = NULL;
		return;
	}
	begins = session->request_startup_func;   // before request_state.c puts its own there
	vars_name = zend_string_init_interned(ZEND_STRL("_SESSION"), true);
	uint32_t settings = 0;
	const zend_ini_entry *entry;
	EACH_PTR(EG(ini_directives), entry) {
		settings += entry->module_number == session->module_number;
	}
	if (settings > SETTINGS_MAX) {
		zend_error_noreturn(E_CORE_ERROR, "cairo: PHP's session extension has %u settings, and Cairo has room for %d", settings, SETTINGS_MAX);
	}
	for (int i = 0; i < FUNCTIONS; i++) {
		zend_function *fn = zend_hash_str_find_ptr(CG(function_table), wrappers[i].name, strlen(wrappers[i].name));
		if (fn != NULL && fn->type == ZEND_INTERNAL_FUNCTION) {
			originals[i] = fn->internal_function.handler;
			fn->internal_function.handler = wrappers[i].handler;
		}
	}
}

const cairo_extension cairo_fiber_session = {
	.startup = session_startup,
	.request_shutdown = session_shutdown,
	.request_keeps = &keeps,
};
