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
#include "switch_guard.h"
#include "own.h"

// The first four are what filter_input() reads, in its order.
#define SUPERGLOBALS 6
static const char *const superglobals[SUPERGLOBALS] = {"_GET", "_POST", "_COOKIE", "_SERVER", "_FILES", "_REQUEST"};
static zend_string *names[SUPERGLOBALS];   // interned, at module startup

typedef struct request_state request_state;
LIBC_SLOT(request_state, state_slot);

// One request's, or while that is in place the thread's own: the two are
// exchanged.
struct request_state {
	state_slot next;
	request_state *prev;               // borrowed; NULL: the first of its list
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
REQUEST_PTR(request_state *, here);  // the one that is in place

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

// Puts what k holds in place and what was there into k.
static void exchange(request_state *k)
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
	sapi_headers_struct headers = SG(sapi_headers);
	SG(sapi_headers) = k->headers;
	k->headers = headers;
	unsigned char sent = SG(headers_sent);
	SG(headers_sent) = k->headers_sent;
	k->headers_sent = sent;
	cairo_header_callback_exchange(&k->on_headers);
	cairo_http_body_exchange(&k->body);
	cairo_filter_input_exchange(k->input);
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
	for (int i = 0; i < SUPERGLOBALS; i++) {
		val_drop(&k->globals[i]);
	}
	val_drop(&k->body);
	for (int i = 0; i < CAIRO_INPUT_KINDS; i++) {
		val_drop(&k->input[i]);
	}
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

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_request_begin, 0, 0, 7)
	ZEND_ARG_INFO(0, body)
	ZEND_ARG_INFO(0, get)
	ZEND_ARG_INFO(0, post)
	ZEND_ARG_INFO(0, cookie)
	ZEND_ARG_INFO(0, server)
	ZEND_ARG_INFO(0, files)
	ZEND_ARG_INFO(0, request)
ZEND_END_ARG_INFO()

// cairo_request_begin(string $body, array $get, array $post, array $cookie,
// array $server, array $files, array $request): void. From here on the
// running request has these superglobals, its body, a status (200), headers
// (none) and a page of its own. The running fiber is its handler's.
static PHP_FUNCTION(cairo_request_begin)
{
	zend_string *body;
	zval *with[SUPERGLOBALS];
	ZEND_PARSE_PARAMETERS_START(1 + SUPERGLOBALS, 1 + SUPERGLOBALS)
		Z_PARAM_STR(body)
		Z_PARAM_ARRAY(with[0])
		Z_PARAM_ARRAY(with[1])
		Z_PARAM_ARRAY(with[2])
		Z_PARAM_ARRAY(with[3])
		Z_PARAM_ARRAY(with[4])
		Z_PARAM_ARRAY(with[5])
	ZEND_PARSE_PARAMETERS_END();
	if (here != NULL) {
		zend_throw_error(NULL, "cairo_request_begin(): the request has begun");
		RETURN_THROWS();
	}
	add_missing(NULL);   // here a fatal error is any function's
	OWN_LIBC_ONE(request_state, made);
	if (!libc_one(made)) {
		zend_throw_error(NULL, "cairo_request_begin(): no memory");
		RETURN_THROWS();
	}
	request_state *k = &libc_at(made);
	for (int i = 0; i < SUPERGLOBALS; i++) {
		val_share(&k->globals[i], with[i]);
	}
	for (int i = 0; i < CAIRO_INPUT_KINDS; i++) {
		val_share(&k->input[i], with[i]);
	}
	val_set_str_shared(&k->body, body);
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
// returned its answer.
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
		names[i] = zend_string_init_interned(superglobals[i], strlen(superglobals[i]), true);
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
		return;
	}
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
