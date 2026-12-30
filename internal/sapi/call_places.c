// See call_places.h.

#include <stddef.h>

#include <php.h>
#include <ext/random/php_random.h>
#include <ext/standard/basic_functions.h>
#include <ext/standard/php_filestat.h>
#include <ext/spl/spl_exceptions.h>
#include <zend_exceptions.h>

#include "call_places.h"
#include "own.h"

static __thread bool seeded;      // the request called mt_srand()
REQUEST_VALS(directory, 1);       // what its last opendir() or dir() opened
static __thread int64_t searcher; // whose text mb_ereg_search_init() set last

static php_random_status_state_mt19937 *mt(void)
{
#if PHP_VERSION_ID >= 80400
	return &RANDOM_G(mt19937);
#else
	return RANDOM_G(mt19937)->state;
#endif
}

static bool rewrites(const url_adapt_state_ex_t *r)
{
	return r->active != 0 || r->url_app.s != NULL || r->form_app.s != NULL;
}

bool cairo_call_places_empty(void)
{
	php_basic_globals *g = TSRMG_BULK_STATIC(basic_globals_id, php_basic_globals *);
	if (UNEXPECTED(g->CurrentStatFile != NULL || g->CurrentLStatFile != NULL)) {
		php_clear_stat_cache(false, NULL, 0);
	}
	return g->strtok_string == NULL && !seeded && Z_ISUNDEF(directory[0])
#if PHP_VERSION_ID >= 80400
		&& Z_ISUNDEF(g->last_http_headers)
#endif
		&& !rewrites(&g->url_adapt_output_ex) && !rewrites(&g->url_adapt_session_ex);
}

// The rewriter's text and place; its tags are the thread's (url_rewriter.tags).
static void move_rewriter(url_adapt_state_ex_t *to, url_adapt_state_ex_t *from)
{
	HashTable *to_tags = to->tags, *from_tags = from->tags;
	*to = *from;
	to->tags = to_tags;
	memset(from, 0, offsetof(url_adapt_state_ex_t, tags));
	from->tags = from_tags;
}

static void drop_rewriter(url_adapt_state_ex_t *r)
{
	text_drop_at(&r->tag);
	text_drop_at(&r->arg);
	text_drop_at(&r->val);
	text_drop_at(&r->buf);
	text_drop_at(&r->result);
	text_drop_at(&r->form_app);
	text_drop_at(&r->url_app);
	text_drop_at(&r->attr_val);
	memset(r, 0, offsetof(url_adapt_state_ex_t, tags));
}

void cairo_call_places_take(cairo_call_places *p)
{
	php_basic_globals *g = TSRMG_BULK_STATIC(basic_globals_id, php_basic_globals *);
	if (g->strtok_string != NULL) {
		p->tok_at = (size_t)(g->strtok_last - ZSTR_VAL(g->strtok_string));
		p->tok_len = g->strtok_len;
		str_move(&p->tok, &g->strtok_string);
		g->strtok_last = NULL;
		g->strtok_len = 0;
	}
#if PHP_VERSION_ID >= 80400
	val_move(&p->http_headers, &g->last_http_headers);
#endif
	val_move(&p->directory, &directory[0]);
	move_rewriter(&p->of_output, &g->url_adapt_output_ex);
	move_rewriter(&p->of_session, &g->url_adapt_session_ex);
	if (seeded) {
		OWN_LIBC_ONE(php_random_status_state_mt19937, state);
		if (libc_one(state)) {
			libc_at(state) = *mt();
			libc_keep(p->seeded, state);
		}
		seeded = RANDOM_G(mt19937_seeded) = false;
	}
}

void cairo_call_places_give(cairo_call_places *p)
{
	cairo_call_places_forget();
	php_basic_globals *g = TSRMG_BULK_STATIC(basic_globals_id, php_basic_globals *);
	if (str_of(&p->tok) != NULL) {
		str_move(&g->strtok_string, &p->tok);
		// unsafe: PHP's field is no const, and strtok() only reads from there.
		g->strtok_last = unsafe_not_const(ZSTR_VAL(g->strtok_string) + p->tok_at);
		g->strtok_len = p->tok_len;
	}
#if PHP_VERSION_ID >= 80400
	val_move(&g->last_http_headers, &p->http_headers);
#endif
	val_move(&directory[0], &p->directory);
	move_rewriter(&g->url_adapt_output_ex, &p->of_output);
	move_rewriter(&g->url_adapt_session_ex, &p->of_session);
	if (libc_in(p->seeded) != NULL) {
		*mt() = *libc_in(p->seeded);
		seeded = RANDOM_G(mt19937_seeded) = true;
		libc_drop(p->seeded);
	}
}

void cairo_call_places_drop(cairo_call_places *p, bool request_memory)
{
	libc_drop(p->seeded);
	if (!request_memory) {
		return;
	}
	str_drop(&p->tok);
	val_drop(&p->http_headers);
	val_drop(&p->directory);
	drop_rewriter(&p->of_output);
	drop_rewriter(&p->of_session);
}

void cairo_call_places_forget(void)
{
	if (cairo_call_places_empty()) {
		return;
	}
	php_basic_globals *g = TSRMG_BULK_STATIC(basic_globals_id, php_basic_globals *);
	str_drop(&g->strtok_string);
	g->strtok_last = NULL;
	g->strtok_len = 0;
#if PHP_VERSION_ID >= 80400
	val_drop(&g->last_http_headers);
#endif
	val_drop(&directory[0]);
	drop_rewriter(&g->url_adapt_output_ex);
	drop_rewriter(&g->url_adapt_session_ex);
	if (seeded) {
		seeded = RANDOM_G(mt19937_seeded) = false;
	}
}

// ---- the functions that PHP tells nobody about ----

enum { MT_SRAND, SRAND, OPENDIR, DIR_, READDIR, REWINDDIR, CLOSEDIR, SEARCH_INIT, SEARCH, SEARCH_POS, SEARCH_REGS, SEARCH_GETREGS, SEARCH_GETPOS, SEARCH_SETPOS, FUNCTIONS };
static zif_handler originals[FUNCTIONS];
static zend_function *known[FUNCTIONS];

// mt_srand(), srand(): with no argument it is a random seed, as any other.
static void seeds(int which, INTERNAL_FUNCTION_PARAMETERS)
{
	originals[which](INTERNAL_FUNCTION_PARAM_PASSTHRU);
	seeded = EG(exception) == NULL;
}

// opendir() and dir(): what they open is what readdir() reads with no
// argument, for this request.
static void opens(int which, INTERNAL_FUNCTION_PARAMETERS)
{
	originals[which](INTERNAL_FUNCTION_PARAM_PASSTHRU);
	zval *opened = return_value;
	if (Z_TYPE_P(return_value) == IS_OBJECT) {
		zval unused;
		opened = zend_read_property(Z_OBJCE_P(return_value), Z_OBJ_P(return_value), ZEND_STRL("handle"), true, &unused);
	}
	if (Z_TYPE_P(opened) == IS_RESOURCE) {
		val_drop(&directory[0]);
		val_share(&directory[0], opened);
	}
}

// readdir(), rewinddir() and closedir(). With no argument PHP takes what the
// thread opened last, which can be another request's.
static void reads(int which, INTERNAL_FUNCTION_PARAMETERS)
{
	if (ZEND_NUM_ARGS() > 1 || (ZEND_NUM_ARGS() == 1 && Z_TYPE_P(ZEND_CALL_ARG(execute_data, 1)) != IS_NULL)) {
		originals[which](INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	if (Z_ISUNDEF(directory[0])) {
		zend_type_error("No resource supplied");
		RETURN_THROWS();
	}
	OWN_ARGS(args, 1);
	val_share(arg(args, 0), &directory[0]);
	if (which == CLOSEDIR) {
		val_drop(&directory[0]);
	}
	own_call_known(known[which], NULL, args, return_value);
}

// mb_ereg_search_*(): mbstring has one search for the thread and no way to
// it from outside. So a search that another request has begun meanwhile is
// refused, in place of matches in that request's text.
static void searches(int which, INTERNAL_FUNCTION_PARAMETERS)
{
	int64_t request = 0;
	cairo_running_task(&request);
	if (which != SEARCH_INIT && searcher != request) {
		zend_throw_exception(spl_ce_RuntimeException, "mb_ereg_search_*() have one search for a PHP thread, and this request has none or lost it to another one while it waited. Use mb_ereg() or preg_match_all()", 0);
		RETURN_THROWS();
	}
	searcher = request;
	originals[which](INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

#define PLACES(X) \
	X(mt_srand, MT_SRAND, seeds) X(srand, SRAND, seeds) \
	X(opendir, OPENDIR, opens) X(dir, DIR_, opens) \
	X(readdir, READDIR, reads) X(rewinddir, REWINDDIR, reads) X(closedir, CLOSEDIR, reads) \
	X(mb_ereg_search_init, SEARCH_INIT, searches) X(mb_ereg_search, SEARCH, searches) \
	X(mb_ereg_search_pos, SEARCH_POS, searches) X(mb_ereg_search_regs, SEARCH_REGS, searches) \
	X(mb_ereg_search_getregs, SEARCH_GETREGS, searches) X(mb_ereg_search_getpos, SEARCH_GETPOS, searches) \
	X(mb_ereg_search_setpos, SEARCH_SETPOS, searches)

#define WRAPPER(name, which, how) \
	static ZEND_NAMED_FUNCTION(placed_##name) { how(which, INTERNAL_FUNCTION_PARAM_PASSTHRU); }
PLACES(WRAPPER)
#undef WRAPPER

static void wrap(const char *name, size_t len, int which, zif_handler with)
{
	zend_function *fn = zend_hash_str_find_ptr(CG(function_table), name, len);
	if (fn != NULL && fn->type == ZEND_INTERNAL_FUNCTION) {
		known[which] = fn;
		originals[which] = fn->internal_function.handler;
		fn->internal_function.handler = with;
	}
}

// Before any PHP thread copies the function table.
static void startup(void)
{
#define WRAP(name, which, how) wrap(#name, sizeof(#name) - 1, which, placed_##name);
	PLACES(WRAP)
#undef WRAP
}

static void request_shutdown(void)
{
	if (!CG(unclean_shutdown)) {
		val_drop(&directory[0]);
	}
}

static void request_end(void)
{
	seeded = false;
	searcher = 0;
}

const cairo_extension cairo_call_places_extension = {
	.startup = startup, .request_shutdown = request_shutdown, .request_end = request_end,
};
