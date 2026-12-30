// See code_registered.h. PHP has each of these once for the thread and ends it
// with the PHP request, which here is the thread's whole life.
#include <php.h>
#include <php_globals.h>
#include <php_ticks.h>
#include <ext/pcre/php_pcre.h>
#include <ext/standard/basic_functions.h>
#include <ext/standard/file.h>
#include <ext/standard/php_filestat.h>

#include "code_registered.h"
#include "own.h"

#define EXCHANGE(type, a, b) do { type was = (a); (a) = (b); (b) = was; } while (0)

void cairo_code_registered_exchange(cairo_code_registered *r)
{
	EXCHANGE(HashTable *, FG(stream_wrappers), r->wrappers);
	EXCHANGE(HashTable *, FG(stream_filters), r->filters);
	EXCHANGE(HashTable *, BG(user_filter_map), r->filter_classes);
	EXCHANGE(php_stream_context *, FG(default_context), r->context);
	EXCHANGE(zend_llist *, BG(user_tick_functions), r->ticks);
	EXCHANGE(zend_llist, PG(tick_functions), r->tickers);
	EXCHANGE(zend_string *, BG(strtok_string), r->tokens);
	EXCHANGE(char *, BG(strtok_last), r->next_token);
	EXCHANGE(size_t, BG(strtok_len), r->tokens_len);
}

void cairo_code_registered_begin(cairo_code_registered *r)
{
	*r = (cairo_code_registered){0};
	zend_llist_init(&r->tickers, PG(tick_functions).size, NULL, 1);
	php_clear_stat_cache(false, NULL, 0);   // what another request saw of a file is not this one's
}

// The lists leave their places first: a destructor of what a tick function
// holds can be code that ticks.
void cairo_code_registered_drop_values(void)
{
	zend_llist_clean(&PG(tick_functions));
	zend_llist *ticks = BG(user_tick_functions);
	BG(user_tick_functions) = NULL;
	if (ticks != NULL) {
		zend_llist_destroy(ticks);
		mem_drop(ticks);
	}
}

static bool a_stream_uses(const php_stream_wrapper *wrapper)
{
	const zend_resource *res;
	EACH_PTR(&EG(regular_list), res) {
		if ((res->type == php_file_le_stream() || res->type == php_file_le_pstream())
			&& ((const php_stream *)res->ptr)->wrapper == wrapper) {
			return true;
		}
	}
	return false;
}

// A wrapper of the app's is a resource, which PHP ends with the request. One
// that an open stream still uses (an object in a cycle has it) stays.
static void drop_wrappers(void)
{
	if (FG(stream_wrappers) == NULL) {
		return;
	}
	int wrappers = zend_fetch_list_dtor_id("stream factory");
	zend_resource *res;
	EACH_PTR(&EG(regular_list), res) {
		if (res->type != wrappers) {
			continue;
		}
		const php_stream_wrapper *wrapper = res->ptr, *has;
		bool own = false;
		EACH_PTR(FG(stream_wrappers), has) {
			own = own || has == wrapper;
		}
		if (own && !a_stream_uses(wrapper)) {
			res_drop(&res);
		}
	}
	table_drop(&FG(stream_wrappers));
}

// Calls a function that PHP keeps an argument of until its next call, so what
// it keeps from then on is no text of a script's.
static void call_with(const char *name, const char *first, const char *second)
{
	zend_function *f = zend_hash_str_find_ptr(EG(function_table), name, strlen(name));
	if (f == NULL || f->type != ZEND_INTERNAL_FUNCTION || EG(exception) != NULL) {
		return;   // PHP has no such extension, or php.ini disables the function
	}
	OWN_ARGS(args, 2);
	OWN_STR(text);
	str_set(&text, first, strlen(first));
	val_set_str(arg(args, 0), &text);
	if (second != NULL) {
		str_set(&text, second, strlen(second));
		val_set_str(arg(args, 1), &text);
	}
	OWN_VAL(result);
	zend_call_known_function(f, NULL, NULL, val_of(&result), second != NULL ? 2 : 1, arg(args, 0), NULL);
}

// spl_autoload_extensions() answers with the very text it was given, to
// whichever script asks: one of a request's own, which each holds.
static zif_handler own_extensions;   // set at module startup
REQUEST_FLAG(extensions_set);

static ZEND_NAMED_FUNCTION(extensions)
{
	if (ZEND_CALL_NUM_ARGS(execute_data) == 1) {
		zval *given = ZEND_CALL_ARG(execute_data, 1);
		if (Z_TYPE_P(given) == IS_STRING && !Z_REFCOUNTED_P(given)) {
			OWN_STR(text);
			str_set(&text, Z_STRVAL_P(given), Z_STRLEN_P(given));
			val_set_str(given, &text);
		}
		extensions_set = true;
	}
	own_extensions(INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

void cairo_code_registered_end(void)
{
	drop_wrappers();
	table_drop(&FG(stream_filters));
	table_drop(&BG(user_filter_map));
	if (FG(default_context) != NULL) {
		zend_resource *context = FG(default_context)->res;
		FG(default_context) = NULL;
		res_drop(&context);
	}
	str_drop(&BG(strtok_string));
	BG(strtok_last) = NULL;
	BG(strtok_len) = 0;
	zend_llist_destroy(&PG(tick_functions));
	if (extensions_set) {
		call_with("spl_autoload_extensions", ".inc,.php", NULL);
		extensions_set = false;
	}
}

#if PHP_VERSION_ID < 80400
// Before PHP 8.4 a program's compiled patterns are kept under the very text
// that the code had.
static void own_patterns(void)
{
	HashTable *patterns = &PCRE_G(pcre_cache);
	if (!PCRE_G(per_request_cache)) {
		return;
	}
	for (uint32_t i = 0; i < patterns->nNumUsed; i++) {
		Bucket *place = &patterns->arData[i];
		if (Z_TYPE(place->val) == IS_UNDEF || !ZSTR_IS_INTERNED(place->key) || (GC_FLAGS(place->key) & IS_STR_PERMANENT) != 0) {
			continue;
		}
		OWN_STR(text);
		str_set(&text, ZSTR_VAL(place->key), ZSTR_LEN(place->key));
		str_move(&place->key, &text);
		zend_string_hash_val(place->key);
		HT_FLAGS(patterns) &= ~HASH_FLAG_STATIC_KEYS;
	}
}
#endif

void cairo_code_registered_forget_strings(void)
{
	php_clear_stat_cache(false, NULL, 0);
#if PHP_VERSION_ID < 80400
	own_patterns();
#endif
	// Twice: it keeps the name it has when that is the one it gets.
	call_with("mb_strlen", "", "8bit");
	call_with("mb_strlen", "", "UTF-8");
	call_with("mb_ereg_search_init", "", NULL);
}

void cairo_code_registered_startup(void)
{
	zend_function *f = zend_hash_str_find_ptr(CG(function_table), ZEND_STRL("spl_autoload_extensions"));
	if (f != NULL && f->type == ZEND_INTERNAL_FUNCTION) {
		own_extensions = f->internal_function.handler;
		f->internal_function.handler = extensions;
	}
}
