// Each request's own superglobals, headers and page in fiber mode. See
// fiber_request.h.

#include <php.h>
#include <SAPI.h>
#include <php_output.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>

#include "fiber_request.h"
#include "fibers.h"
#include "filter_input.h"
#include "header_callback.h"
#include "http_input.h"
#include "http_stream.h"
#include "superglobals.h"
#include "switch_guard.h"
#include "own.h"

#define SUPERGLOBALS CAIRO_SUPERGLOBALS
// The first four are what filter_input() reads, in its order.
const char *const cairo_superglobal_names[SUPERGLOBALS] = {"_GET", "_POST", "_COOKIE", "_SERVER", "_FILES", "_REQUEST"};
static zend_string *names[SUPERGLOBALS];   // interned, at module startup

typedef struct request_state request_state;
LIBC_SLOT(request_state, state_slot);

// One request's, or while that is in place the thread's own: the two are
// exchanged.
struct request_state {
	state_slot next;
	request_state *prev;               // borrowed; NULL: the first of its list
	zval event;                // what its superglobals are made of, until they are built
	bool built;                // globals and input are the request's, and change places with the thread's
	zval globals[SUPERGLOBALS];
	sapi_headers_struct headers;
	unsigned char headers_sent;
	cairo_header_callback on_headers;
	bool takes_output;
	const zend_fiber_context *handler;  // whose echo is the page; compared, never followed
	zval body;                 // for php://input
	zval input[CAIRO_INPUT_KINDS];  // for filter_input()
};

// The thread's: libc's memory, because a state is let go of inside a fiber
// switch, and what its fields hold is the PHP request's.
static __thread state_slot live;    // of the requests in flight
static __thread state_slot over;    // to be freed, once no switch is under way
static __thread state_slot spare;   // of the request that was let go of last, which holds nothing: for the next one
REQUEST_PTR(request_state *, here);  // the one that is in place
REQUEST_PTR(zend_function *, build_fn);

// Where a superglobal is in the table of globals: a place is looked at
// first and the table asked only when it has another name.
static __thread uint32_t places[SUPERGLOBALS];

static zval *global(int i)
{
	HashTable *t = &EG(symbol_table);
	uint32_t at = places[i];
	if (at < t->nNumUsed && t->arData[at].key == names[i] && Z_TYPE(t->arData[at].val) != IS_UNDEF) {
		return &t->arData[at].val;
	}
	zval *found = zend_hash_find(t, names[i]);
	if (found != NULL) {
		places[i] = (uint32_t)((Bucket *)found - t->arData);
	}
	return found;
}

// A superglobal that the app unset is null from then on: every request has
// a place for its own.
static void add_missing(void *unused)
{
	(void)unused;
	for (int i = 0; i < SUPERGLOBALS; i++) {
		if (global(i) == NULL) {
			zval null;
			ZVAL_NULL(&null);
			zend_hash_add_new(&EG(symbol_table), names[i], &null);
		}
	}
}

static bool one_missing(void)
{
	for (int i = 0; i < SUPERGLOBALS; i++) {
		if (global(i) == NULL) {
			return true;
		}
	}
	return false;
}

static void exchange_globals(request_state *k)
{
	if (UNEXPECTED(one_missing())) {
		cairo_switch_guarded(add_missing, NULL);
	}
	for (int i = 0; i < SUPERGLOBALS; i++) {
		zval *place = global(i);
		if (EXPECTED(place != NULL)) {
			val_swap(place, &k->globals[i]);
		}
	}
	cairo_filter_input_exchange(k->input);
}

// Puts what k holds in place and what was there into k. A request that has
// used no superglobal leaves the thread's where they are.
static void exchange(request_state *k)
{
	if (k->built) {
		exchange_globals(k);
	}
	sapi_headers_struct headers = SG(sapi_headers);
	SG(sapi_headers) = k->headers;
	k->headers = headers;
	unsigned char sent = SG(headers_sent);
	SG(headers_sent) = k->headers_sent;
	k->headers_sent = sent;
	cairo_header_callback_exchange(&k->on_headers);
	cairo_http_body_exchange(&k->body);
}

static void unlink_state(request_state *k, state_slot *list, state_slot *to)
{
	state_slot *at = k->prev != NULL ? &k->prev->next : list;
	OWN_LIBC_ONE(request_state, out);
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

// Lets go of what a state holds. A value of a superglobal can be an object
// that the app put there, whose destructor is the app's code: what that
// throws has nobody to catch it, and is told in the log.
static void let_go(request_state *k)
{
	if (k->built) {
		for (int i = 0; i < SUPERGLOBALS; i++) {
			val_drop(&k->globals[i]);
		}
		for (int i = 0; i < CAIRO_INPUT_KINDS; i++) {
			val_drop(&k->input[i]);
		}
	}
	val_drop(&k->event);
	val_drop(&k->body);
	cairo_header_callback_drop(&k->on_headers);
	zend_llist_destroy(&k->headers.headers);
	mem_drop(k->headers.mimetype);
	mem_drop(k->headers.http_status_line);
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

static void sweep(void)
{
	while (libc_in(over) != NULL) {
		OWN_LIBC_ONE(request_state, out);
		libc_take(out, over);
		libc_move(over, libc_at(out).next);
		if (libc_in(over) != NULL) {
			libc_in(over)->prev = NULL;
		}
		let_go(&libc_at(out));
		libc_at(out).built = false;
		libc_at(out).headers = (sapi_headers_struct){.http_response_code = 0};
		libc_at(out).headers_sent = 0;
		libc_keep(spare, out);
	}
}

static bool empty(void)
{
	return here == NULL;
}

static void *take(void)
{
	request_state *k = here;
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
	.empty = empty, .take = take, .give = give, .drop = drop, .sweep = sweep,
};

bool cairo_request_begun(void)
{
	return here != NULL;
}

bool cairo_request_takes_output(void)
{
	return here != NULL && here->takes_output && cairo_fiber_owner() == here->handler;
}

bool cairo_request_waits_for_use(void)
{
	return here != NULL && !here->built;
}

static zend_function *builder(void)
{
	if (build_fn == NULL) {
		OWN_STR(class);
		str_set_lit(&class, "Cairo\\Internal\\Superglobals");
		zend_class_entry *ce = zend_lookup_class(str_of(&class));
		build_fn = ce != NULL ? zend_hash_str_find_ptr(&ce->function_table, ZEND_STRL("of")) : NULL;
	}
	return build_fn;
}

// Superglobals::of() in the runtime's PHP makes the arrays. PHP reads a
// request's input before any code of the app runs, so a warning of that (a
// query with more than max_input_vars) is for the log and not for an error
// handler of the app, which would be called in the middle of whatever used
// the superglobal first. No code of the app runs in here.
void cairo_request_superglobals(void)
{
	if (!cairo_request_waits_for_use() || builder() == NULL) {
		return;
	}
	OWN_ARGS(args, 1);
	OWN_VAL(built);
	OWN_VAL(handler);
	val_move(arg(args, 0), &here->event);
	val_move(&handler, &EG(user_error_handler));
	bool made = own_call_known(build_fn, NULL, args, &built) && Z_TYPE_P(val_of(&built)) == IS_ARRAY;
	val_move(&EG(user_error_handler), &handler);
	if (!made) {
		val_move(&here->event, arg(args, 0));   // the next use tries again
		return;
	}
	for (int i = 0; i < SUPERGLOBALS; i++) {
		zval *with = zend_hash_index_find(Z_ARRVAL_P(val_of(&built)), i);
		if (with == NULL) {
			continue;   // of() names all six
		}
		val_share(&here->globals[i], with);
		if (i < CAIRO_INPUT_KINDS) {
			val_share(&here->input[i], with);
		}
	}
	add_missing(NULL);   // here a fatal error is any function's
	here->built = true;
	exchange_globals(here);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_request_begin, 0, 0, 1)
	ZEND_ARG_INFO(0, event)
ZEND_END_ARG_INFO()

// cairo_request_begin(array $event): void. From here on the running request
// has a body, a status (200), headers (none) and a page of its own, and
// superglobals from where its code first uses one (superglobals.h). The
// running fiber is its handler's.
static PHP_FUNCTION(cairo_request_begin)
{
	zval *event;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_ARRAY(event)
	ZEND_PARSE_PARAMETERS_END();
	if (here != NULL) {
		zend_throw_error(NULL, "cairo_request_begin(): the request has begun");
		RETURN_THROWS();
	}
	cairo_superglobals_watch();
	OWN_LIBC_ONE(request_state, made);
	if (libc_in(spare) != NULL) {
		libc_take(made, spare);
	} else if (!libc_one(made)) {
		zend_throw_error(NULL, "cairo_request_begin(): no memory");
		RETURN_THROWS();
	}
	request_state *k = &libc_at(made);
	val_share(&k->event, event);
	zval *body = zend_hash_str_find(Z_ARRVAL_P(event), ZEND_STRL("body"));
	if (body != NULL && Z_TYPE_P(body) == IS_STRING) {
		val_share(&k->body, body);
	} else {
		ZVAL_EMPTY_STRING(&k->body);
	}
	zend_llist_init(&k->headers.headers, sizeof(sapi_header_struct), (llist_dtor_func_t)sapi_free_header, 0);
	k->headers.http_response_code = 200;
	k->takes_output = true;
	k->handler = EG(current_fiber_context);
	if (libc_in(live) != NULL) {
		libc_in(live)->prev = k;
	}
	libc_move(k->next, live);
	libc_keep(live, made);
	here = libc_in(live);
	exchange(here);
}

// What the code of a handler used of PHP's own ways to answer.
enum { WROTE = 1, SET_HEAD = 2, EXITED = 4 };

bool cairo_request_set_head(void)
{
	const sapi_headers_struct *h = &SG(sapi_headers);
	return h->headers.count > 0 || (h->http_response_code != 0 && h->http_response_code != 200)
		|| cairo_header_callback_is_set();
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_request_used, 0, 0, 0)
ZEND_END_ARG_INFO()

// cairo_request_used(): int says what the handler that has just returned
// used of PHP's own ways to answer (the bits above), 0 for one that only
// returned its answer: what is written after that is no page.
static PHP_FUNCTION(cairo_request_used)
{
	ZEND_PARSE_PARAMETERS_NONE();
	zend_long used = 0;
	if (here != NULL && (cairo_http_wrote() || php_output_get_level() > 0)) {
		used |= WROTE;
	}
	if (cairo_request_set_head()) {
		used |= SET_HEAD;
	}
	if (cairo_guard_exited()) {
		used |= EXITED;
	}
	if (used == 0 && here != NULL) {
		here->takes_output = false;
	}
	RETURN_LONG(used);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_request_stray, 0, 0, 0)
ZEND_END_ARG_INFO()

// cairo_request_stray(): void. What the running handler wrote is no page:
// it goes to the server's output, and so does what it writes from here on.
static PHP_FUNCTION(cairo_request_stray)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (!cairo_request_takes_output()) {
		return;
	}
	here->takes_output = false;
	OWN_VAL(text);
	if (cairo_http_page_end(val_out(&text))) {
		sapi_module.ub_write(Z_STRVAL_P(val_of(&text)), Z_STRLEN_P(val_of(&text)));
	}
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_request_takes_output, 0, 0, 0)
ZEND_END_ARG_INFO()

// cairo_request_takes_output(): bool. Whether what runs is a handler of
// fiber mode whose echo is its page: until its answer is known.
static PHP_FUNCTION(cairo_request_takes_output)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_BOOL(cairo_request_takes_output());
}

static const zend_function_entry functions[] = {
	PHP_FE(cairo_request_takes_output, arginfo_cairo_request_takes_output)
	PHP_FE(cairo_request_begin, arginfo_cairo_request_begin)
	PHP_FE(cairo_request_used, arginfo_cairo_request_used)
	PHP_FE(cairo_request_stray, arginfo_cairo_request_stray)
	PHP_FE_END
};

static void startup(void)
{
	for (int i = 0; i < SUPERGLOBALS; i++) {
		names[i] = zend_string_init_interned(cairo_superglobal_names[i], strlen(cairo_superglobal_names[i]), true);
	}
}

// The PHP request ends: the thread has its own back, and what the requests
// in flight held goes. After a fatal error PHP drops that memory as it is.
static void request_shutdown(void)
{
	bool clean = !CG(unclean_shutdown);
	if (here != NULL && clean) {
		take();
	}
	request_forget(here);
	while (libc_in(live) != NULL) {
		unlink_state(libc_in(live), &live, &over);
	}
	if (clean) {
		sweep();
		libc_drop(spare);
		return;
	}
	libc_drop(spare);
	while (libc_in(over) != NULL) {
		OWN_LIBC_ONE(request_state, out);
		libc_take(out, over);
		libc_move(over, libc_at(out).next);
	}
}

const cairo_extension cairo_fiber_request = {
	.startup = startup,
	.request_shutdown = request_shutdown,
	.functions = functions,
	.request_keeps = &keeps,
};
