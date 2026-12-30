// See code_extensions.h. PHP ends each of these with the PHP request, which
// here is the thread's whole life.
#include <dlfcn.h>
#include <pthread.h>
#include <string.h>

#include <php.h>
#include <ext/standard/basic_functions.h>

#include "code_extensions.h"
#include "copied_layouts.h"
#include "last_errors.h"
#include "own.h"

#define EXCHANGE(type, a, b) do { type was = (a); (a) = (b); (b) = was; } while (0)

// libxml2's own two for the thread, a function and its argument: weak, and
// looked up where libxml2 came with a library that PHP loaded, as the ones
// in last_errors.c.
extern void **__xmlStructuredError(void) __attribute__((weak));
extern void **__xmlStructuredErrorContext(void) __attribute__((weak));

static struct {
	void **(*on_error)(void);
	void **(*on_error_of)(void);
} xml2;
static const zend_module_entry *zlib_module;
static pthread_once_t once = PTHREAD_ONCE_INIT;

static void find(void)
{
	void *on_error = __xmlStructuredError != NULL ? (void *)__xmlStructuredError : dlsym(RTLD_DEFAULT, "__xmlStructuredError");
	void *of = __xmlStructuredErrorContext != NULL ? (void *)__xmlStructuredErrorContext : dlsym(RTLD_DEFAULT, "__xmlStructuredErrorContext");
	if (on_error != NULL && of != NULL) {
		xml2.on_error = (void **(*)(void))on_error;
		xml2.on_error_of = (void **(*)(void))of;
	}
	zlib_module = zend_hash_str_find_ptr(&module_registry, ZEND_STRL("zlib"));
}

// The globals of this thread, looked up at its first script: the module
// registry is complete before any thread starts.
static __thread struct {
	bool looked;
	cairo_libxml_globals *xml;
	void **on_error, **on_error_of;
	cairo_mysqli_globals *mysqli;
	cairo_zlib_globals *zlib;
} of;

static void look(void)
{
	if (of.looked) {
		return;
	}
	pthread_once(&once, find);
	if (xml2.on_error != NULL) {   // the list and what libxml2 calls go together
		of.xml = cairo_globals_of("libxml", sizeof(cairo_libxml_globals));
		of.on_error = xml2.on_error();
		of.on_error_of = xml2.on_error_of();
	}
	of.mysqli = cairo_globals_of("mysqli", sizeof(cairo_mysqli_globals));
	of.zlib = cairo_globals_of("zlib", sizeof(cairo_zlib_globals));
	of.looked = true;
}

// ---- the random numbers ----------------------------------------------------
// The sequence of mt_rand() is two and a half KiB: it moves only where code
// asked for one with a seed. Without a seed every script draws from the
// thread's, which nobody can foretell.
static __thread bool seeded;   // the sequence in place is of a seed
static zif_handler own_mt_srand, own_srand;

static php_random_status_state_mt19937 *sequence(void)
{
#if PHP_VERSION_ID >= 80400
	return &RANDOM_G(mt19937);
#else
	return RANDOM_G(mt19937)->state;
#endif
}

static ZEND_NAMED_FUNCTION(seed)
{
	own_mt_srand(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	seeded = true;
}

static ZEND_NAMED_FUNCTION(seed_by_srand)
{
	own_srand(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	seeded = true;
}

static void exchange_random(cairo_code_extensions *e)
{
	if (!seeded && !e->seeded) {
		return;
	}
	php_random_status_state_mt19937 was = *sequence();
	if (e->seeded) {
		*sequence() = e->random;
	}
	if (seeded) {
		e->random = was;
	}
	EXCHANGE(bool, seeded, e->seeded);
	RANDOM_G(mt19937_seeded) = seeded;   // no seed: PHP draws one at the next number
}

// ---- the variables added to links ------------------------------------------
// All but the tags, which are the ini setting's.
static void exchange_links(url_adapt_state_ex_t *now, url_adapt_state_ex_t *other)
{
	if (now->active == 0 && now->url_app.s == NULL && other->active == 0 && other->url_app.s == NULL) {
		return;
	}
	EXCHANGE(url_adapt_state_ex_t, *now, *other);
	EXCHANGE(HashTable *, now->tags, other->tags);
}

static void end_links(url_adapt_state_ex_t *now)
{
	text_drop_at(&now->tag);
	text_drop_at(&now->arg);
	text_drop_at(&now->val);
	text_drop_at(&now->buf);
	text_drop_at(&now->result);
	text_drop_at(&now->form_app);
	text_drop_at(&now->url_app);
	text_drop_at(&now->attr_val);
	HashTable *tags = now->tags;
	*now = (url_adapt_state_ex_t){.tags = tags};
}

// ---- all of them -----------------------------------------------------------

void cairo_code_extensions_exchange(cairo_code_extensions *e)
{
	val_swap(&PG(http_globals)[TRACK_VARS_SERVER], &e->server);
	if (of.xml != NULL) {
		val_swap(&of.xml->stream_context, &e->streams);
		EXCHANGE(zend_llist *, of.xml->error_list, e->errors);
		EXCHANGE(void *, *of.on_error, e->on_error);
		EXCHANGE(void *, *of.on_error_of, e->on_error_of);
		EXCHANGE(zend_fcall_info_cache, of.xml->entity_loader_callback, e->loader);
		EXCHANGE(bool, of.xml->entity_loader_disabled, e->loader_disabled);
	}
	if (of.mysqli != NULL) {
		EXCHANGE(zend_long, of.mysqli->report_mode, e->report);
	}
	if (of.zlib != NULL) {
		EXCHANGE(void *, of.zlib->ob_gzhandler, e->gzip);
		EXCHANGE(bool, of.zlib->handler_registered, e->gzip_started);
		EXCHANGE(int, of.zlib->compression_coding, e->gzip_coding);
	}
#if PHP_VERSION_ID >= 80400
	val_swap(&BG(last_http_headers), &e->headers);
#endif
	exchange_links(&BG(url_adapt_output_ex), &e->added);
	exchange_links(&BG(url_adapt_session_ex), &e->session);
	exchange_random(e);
}

void cairo_code_extensions_begin(cairo_code_extensions *e)
{
	look();
	ZVAL_UNDEF(&e->server);
	val_share(&e->server, &PG(http_globals)[TRACK_VARS_SERVER]);   // PHP counts on an array
	ZVAL_UNDEF(&e->streams);
	ZVAL_UNDEF(&e->headers);
	e->errors = NULL;
	e->on_error = e->on_error_of = NULL;
	e->loader = empty_fcall_info_cache;
	e->loader_disabled = of.xml != NULL && of.xml->entity_loader_disabled;
	e->report = of.mysqli != NULL ? of.mysqli->report_mode : 0;
	e->gzip = NULL;
	e->gzip_started = false;
	e->gzip_coding = 0;
	e->added = e->session = (url_adapt_state_ex_t){0};
	e->seeded = false;
	if (of.xml != NULL && of.xml->error_list != NULL) {   // the switch is on, with no error yet
		const zend_llist *threads = of.xml->error_list;
		OWN_MEM(zend_llist, list);
		mem_new(list, 1);
		zend_llist_init(&mem_at(list, 0), threads->size, threads->dtor, threads->persistent);
		e->errors = mem_give(list);
		e->on_error = *of.on_error;
		e->on_error_of = *of.on_error_of;
	}
}

void cairo_code_extensions_drop_values(void)
{
	if (of.xml != NULL && ZEND_FCC_INITIALIZED(of.xml->entity_loader_callback)) {
		zend_fcall_info_cache loader = of.xml->entity_loader_callback;
		of.xml->entity_loader_callback = empty_fcall_info_cache;
		zend_fcc_dtor(&loader);
	}
}

void cairo_code_extensions_end(void)
{
	if (of.xml != NULL) {
		val_drop(&of.xml->stream_context);
		if (of.xml->error_list != NULL) {
			zend_llist_destroy(of.xml->error_list);
			mem_drop(of.xml->error_list);
		}
		*of.on_error = *of.on_error_of = NULL;
	}
	if (of.zlib != NULL) {
		zlib_module->request_shutdown_func(zlib_module->type, zlib_module->module_number);
	}
#if PHP_VERSION_ID >= 80400
	val_drop(&BG(last_http_headers));
#endif
	end_links(&BG(url_adapt_output_ex));
	end_links(&BG(url_adapt_session_ex));
	val_drop(&PG(http_globals)[TRACK_VARS_SERVER]);
	seeded = RANDOM_G(mt19937_seeded) = false;
}

static void wrap(const char *name, zif_handler *own, zif_handler with)
{
	zend_function *f = zend_hash_str_find_ptr(CG(function_table), name, strlen(name));
	if (f != NULL && f->type == ZEND_INTERNAL_FUNCTION) {
		*own = f->internal_function.handler;
		f->internal_function.handler = with;
	}
}

void cairo_code_extensions_startup(void)
{
	wrap("mt_srand", &own_mt_srand, seed);
	wrap("srand", &own_srand, seed_by_srand);
}
