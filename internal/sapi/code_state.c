// The code of each request, where scripts run side by side in fiber mode.
//
// A script defines functions, classes and constants, includes files once and
// leaves globals behind, and PHP keeps all of it for the PHP request, which
// in fiber mode is the thread's life. Under PHP-FPM each request has a PHP
// request of its own, and so has one in classic mode, at the price of a
// thread for as long as the script waits. Here each request that runs a
// script has a set of PHP's own tables of its own instead, on a thread that
// runs many: at a switch to a fiber of another request the tables are
// exchanged, pointer by pointer, so PHP and its extensions find what is the
// running request's where they always look.
//
// A set begins as the thread's own: PHP's functions and classes, Cairo's and
// what the app loaded before it served. What the script adds comes behind
// that and is cut off again when the request is over, so the next request
// takes a set that is there already.
//
// It is the state that `holds_code` (extension.h): in place before every
// other state of the request and gone after them, and never while the
// thread's own loop runs, which loads classes of Cairo's for the thread.
#include <php.h>
#include <SAPI.h>
#include <php_globals.h>
#include <zend_arena.h>
#include <zend_constants.h>
#include <zend_exceptions.h>
#include <zend_fibers.h>
#include <zend_map_ptr.h>
#include <zend_virtual_cwd.h>
#include <ext/standard/basic_functions.h>

#include "code_closures.h"
#include "code_extensions.h"
#include "code_loaders.h"
#include "code_mbstring.h"
#include "code_registered.h"
#include "code_settings.h"
#include "code_state.h"
#include "code_tables.h"
#include "env_hook.h"
#include "own.h"

#define ARENA (64 * 1024)
#define POOL_MAX 64   // sets that wait for a request; one is about 300 KiB

typedef struct code_state code_state;
LIBC_SLOT(code_state, code_slot);

// One request's, or while that is in place the thread's own: the two are
// exchanged.
struct code_state {
	code_slot next;
	cairo_code_tables tables;
	cairo_code_closures closures;
	cairo_code_registered registered;
	HashTable symbols;
	HashTable included;
	// Names of classes whose loaders run right now. PHP answers a second look
	// for one with "not there", which is for the code of the loader itself.
#if PHP_VERSION_ID >= 80600
	HashTable autoloading;
#else
	HashTable *autoloading;
#endif
	zend_arena *arena;
	HashTable *shutdown;        // register_shutdown_function()
	zval loaders;               // spl_autoload_register(), see code_loaders.c
	zval environment;           // its CGI variables, for getenv()
	cwd_state directory;
	zval on_error, on_exception;
	int on_error_level;
	cairo_code_settings settings;
	cairo_code_mbstring mbstring;
	cairo_code_extensions extensions;
	zend_stack error_levels, error_handlers, exception_handlers;
	uint32_t next_key;          // the number in the name of the next class or function that a file declares in an if
	bool finished;              // what it held has gone once
	bool died;                  // of a fatal error
	bool kept;                  // its classes still have objects: it is for nobody else
};

static __thread code_slot live;   // of the requests in flight
static __thread code_slot over;   // to be ended, once no switch is under way
static __thread code_slot idle;   // for the next request
static __thread uint32_t idle_count;
static __thread uint32_t under_way;   // scripts that have begun and not finished
static __thread uint32_t uncollected; // that finished since PHP's collector ran for them
REQUEST_PTR(code_state *, here);  // the one that is in place

// The thread's working directory. PHP keeps it to itself where it is a
// library, but tells where the realpath cache is, a field beside it.
static cwd_state *directory_now(void)
{
	return &((virtual_cwd_globals *)((char *)realpath_cache_get_buckets()
		- offsetof(virtual_cwd_globals, realpath_cache)))->cwd;
}

#define EXCHANGE(type, a, b) do { type was = (a); (a) = (b); (b) = was; } while (0)

static void exchange(code_state *k)
{
	cairo_code_tables_exchange(&k->tables);
	cairo_code_closures_exchange(&k->closures);
	cairo_code_registered_exchange(&k->registered);
	cairo_code_extensions_exchange(&k->extensions);
	EXCHANGE(HashTable, EG(symbol_table), k->symbols);
	EXCHANGE(HashTable, EG(included_files), k->included);
#if PHP_VERSION_ID >= 80600
	EXCHANGE(HashTable, EG(autoload_current_classnames), k->autoloading);
#else
	EXCHANGE(HashTable *, EG(in_autoload), k->autoloading);
#endif
	EXCHANGE(zend_arena *, CG(arena), k->arena);
	EXCHANGE(HashTable *, BG(user_shutdown_function_names), k->shutdown);
	EXCHANGE(cwd_state, *directory_now(), k->directory);
	cairo_code_loaders_exchange(&k->loaders);
	cairo_cgi_env_exchange(&k->environment);
	val_swap(&EG(user_error_handler), &k->on_error);
	val_swap(&EG(user_exception_handler), &k->on_exception);
	EXCHANGE(int, EG(user_error_handler_error_reporting), k->on_error_level);
	EXCHANGE(zend_stack, EG(user_error_handlers_error_reporting), k->error_levels);
	EXCHANGE(zend_stack, EG(user_error_handlers), k->error_handlers);
	EXCHANGE(zend_stack, EG(user_exception_handlers), k->exception_handlers);
	EXCHANGE(uint32_t, CG(rtd_key_counter), k->next_key);
}

static void to_list(code_slot *list, code_state *k, code_slot *from)
{
	code_slot *at = from;
	while (libc_in(*at) != NULL && libc_in(*at) != k) {
		at = &libc_in(*at)->next;
	}
	if (libc_in(*at) == NULL) {
		return;
	}
	OWN_LIBC_ONE(code_state, out);
	libc_take(out, *at);
	libc_move(*at, libc_at(out).next);
	libc_move(libc_at(out).next, *list);
	libc_keep(*list, out);
}

// ---- the state of a request (cairo_request_keeps) ----------------------------

// Code is in place that goes. PHP's collector runs destructors in a fiber of
// its own, and the switch back from it must not take the code for what a
// request that is over left behind (cairo_state_enter()).
REQUEST_FLAG(ending);

static bool empty(void)
{
	return here == NULL || ending;
}

static void *take(void)
{
	code_state *k = here;
	cairo_code_mbstring_out(&k->mbstring);
	cairo_code_settings_take(&k->settings);
	exchange(k);
	cairo_code_mbstring_in(NULL);
	here = NULL;
	return k;
}

static void give(void *state)
{
	here = state;
	cairo_code_mbstring_out(NULL);
	exchange(here);
	cairo_code_settings_give(&here->settings);
	cairo_code_mbstring_in(&here->mbstring);
}

static void drop(void *state)
{
	to_list(&over, state, &live);
}

// ---- a script begins ---------------------------------------------------------

static const char *const superglobals[] = {"_GET", "_POST", "_COOKIE", "_SERVER", "_FILES", "_REQUEST"};

// The globals that a script finds under PHP-FPM: the superglobals, which the
// request's other states put in place, and those of the command line. What
// server.php has among its own is not the script's.
static void first_globals(HashTable *globals)
{
	zend_hash_init(globals, 64, NULL, ZVAL_PTR_DTOR, 0);
	for (size_t i = 0; i < sizeof(superglobals) / sizeof(superglobals[0]); i++) {
		zval null;
		ZVAL_NULL(&null);
		zend_hash_str_add_new(globals, superglobals[i], strlen(superglobals[i]), &null);
	}
	zend_is_auto_global(ZSTR_KNOWN(ZEND_STR_AUTOGLOBAL_ENV));   // made at its first mention, for the thread
	static const char *const more[] = {"_ENV", "argv", "argc"};
	for (size_t i = 0; i < sizeof(more) / sizeof(more[0]); i++) {
		zval *has = zend_hash_str_find_ind(&EG(symbol_table), more[i], strlen(more[i]));
		if (has != NULL) {
			OWN_VAL(copy);
			ZVAL_DEREF(has);
			val_share(&copy, has);
			zval *place = zend_hash_str_add_empty_element(globals, more[i], strlen(more[i]));
			val_move(place, &copy);
		}
	}
}

// What the app loaded before it served is included. Cairo's own files are no
// business of the script's (get_included_files()).
static void same_files(HashTable *files)
{
	zend_hash_init(files, 64, NULL, NULL, 0);
	zend_string *file;
	const void *none;
	EACH_STR_KEY_PTR(&EG(included_files), file, none) {
		if (file != NULL && !cairo_is_own_file(file)) {
			zend_hash_add_empty_element(files, file);
		}
	}
}

static void same_directory(cwd_state *directory)
{
	OWN_MEM(char, path);
	const cwd_state *now = directory_now();
	size_t len = now->cwd_length;
	mem_new(path, len + 1);
	mem_write(path, 0, now->cwd, len + 1);
	directory->cwd_length = len;
	directory->cwd = mem_give(path);
}

static bool begin(code_state *k)
{
	if (!cairo_code_tables_begin(&k->tables)) {
		return false;
	}
	cairo_code_closures_begin(&k->closures);
	cairo_code_registered_begin(&k->registered);
	cairo_code_extensions_begin(&k->extensions);
	first_globals(&k->symbols);
	same_files(&k->included);
	same_directory(&k->directory);
#if PHP_VERSION_ID >= 80600
	zend_hash_init(&k->autoloading, 8, NULL, NULL, 0);
#else
	k->autoloading = NULL;
#endif
	k->shutdown = NULL;
	k->finished = false;
	k->died = false;
	k->arena = zend_arena_create(ARENA);
	array_init(&k->loaders);
	ZVAL_UNDEF(&k->environment);
	val_share(&k->on_error, &EG(user_error_handler));
	val_share(&k->on_exception, &EG(user_exception_handler));
	k->on_error_level = EG(user_error_handler_error_reporting);
	cairo_code_settings_begin(&k->settings);
	zend_stack_init(&k->error_levels, sizeof(int));
	zend_stack_init(&k->error_handlers, sizeof(zval));
	zend_stack_init(&k->exception_handlers, sizeof(zval));
	cairo_code_mbstring_begin(&k->mbstring);
	k->next_key = CG(rtd_key_counter);   // PHP keeps each name for the thread's life: the same ones for every script
	return true;
}

static void install(void *state)
{
	give(state);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_none, 0, 0, 0)
ZEND_END_ARG_INFO()
ZEND_BEGIN_ARG_INFO_EX(arginfo_finish, 0, 0, 1)
	ZEND_ARG_TYPE_INFO(0, clean, _IS_BOOL, 0)
ZEND_END_ARG_INFO()

// cairo_code_begin(): void. From here on the running request has functions,
// classes, constants, included files and global variables of its own, as
// under PHP-FPM.
static PHP_FUNCTION(cairo_code_begin)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (here != NULL) {
		zend_throw_error(NULL, "cairo_code_begin(): the request has begun a script");
		RETURN_THROWS();
	}
	OWN_LIBC_ONE(code_state, made);
	if (libc_in(idle) != NULL) {
		libc_take(made, idle);
		libc_move(idle, libc_at(made).next);
		idle_count--;
	} else {
		libc_one(made);
	}
	if (libc_in(made) == NULL || !begin(&libc_at(made))) {
		if (libc_in(made) != NULL) {
			cairo_code_tables_end(&libc_at(made).tables);
		}
		zend_throw_error(NULL, "cairo_code_begin(): no memory");
		RETURN_THROWS();
	}
	libc_move(libc_at(made).next, live);
	libc_keep(live, made);
	under_way++;
	cairo_local_states_around(install, libc_in(live));
}

// ---- and ends ----------------------------------------------------------------

// What a destructor throws has nobody to catch it, and is told in the log.
static void tell_thrown(void)
{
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

static bool is_superglobal(zend_string *name)
{
	return name != NULL && ZSTR_VAL(name)[0] == '_' && zend_hash_exists(CG(auto_globals), name);
}

// The script's global variables go, the last first, as PHP ends a request's:
// each leaves the table before its destructor runs, which can wait or look.
static void drop_globals(void)
{
	HashTable *globals = &EG(symbol_table);
	for (uint32_t i = globals->nNumUsed; i-- > 0;) {
		if (i >= globals->nNumUsed) {
			continue;   // a destructor made the table shorter
		}
		Bucket *place = &globals->arData[i];
		if (Z_TYPE(place->val) == IS_UNDEF || is_superglobal(place->key)) {
			continue;
		}
		OWN_VAL(gone);
		if (Z_TYPE(place->val) != IS_INDIRECT) {
			val_move(&gone, &place->val);
		} else {
			val_move(&gone, Z_INDIRECT(place->val));
		}
		zend_hash_del_ind(globals, place->key);
	}
}

static void drop_handlers(void)
{
	val_drop(&EG(user_error_handler));
	val_drop(&EG(user_exception_handler));
	zend_stack_clean(&EG(user_error_handlers_error_reporting), NULL, 1);
	zend_stack_clean(&EG(user_error_handlers), (void (*)(void *))ZVAL_PTR_DTOR, 1);
	zend_stack_clean(&EG(user_exception_handlers), (void (*)(void *))ZVAL_PTR_DTOR, 1);
}

// What a script leaves in cycles (a container and its services, with their
// connections) is PHP's collector's to find: PHP-FPM ends a request with every
// object of it, and here others' are among them. The collector also goes over
// what the scripts under way hold, so it runs once as many have finished as
// there are: a script pays for one, however many run beside it.
static void collect(void)
{
	if (++uncollected >= under_way) {
		uncollected = 0;
		zend_gc_collect_cycles();
		tell_thrown();
	}
	under_way--;
}

// What the code holds is let go of, with the code still there.
static void drop_values(code_state *k)
{
	drop_globals();
	tell_thrown();
	drop_handlers();
	cairo_code_registered_drop_values();
	cairo_code_extensions_drop_values();
	zval none;
	ZVAL_UNDEF(&none);
	cairo_code_loaders_exchange(&none);
	val_drop(&none);
	cairo_code_tables_drop_values(&k->tables);
	tell_thrown();
	if (k->finished) {
		return;
	}
	k->finished = true;   // the first time: a destructor can have left more for the second
	if (k->died) {
		under_way--;   // its cycles are the next one's to collect: others' destructors run there
	} else {
		collect();
	}
}

// As drop_values(), with no destructor where a fatal error ended the script.
static void let_go(code_state *k)
{
	if (k->died) {
		cairo_objects_silence();
	}
	drop_values(k);
	if (k->died) {
		cairo_objects_speak();
	}
}

// cairo_code_finish(bool $clean): void. The script has run and its shutdown
// functions too: what its variables, statics and handlers hold goes, whose
// destructors can still write to the page. Not $clean: a fatal error ended
// it.
static PHP_FUNCTION(cairo_code_finish)
{
	bool clean;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_BOOL(clean)
	ZEND_PARSE_PARAMETERS_END();
	if (here == NULL) {
		return;
	}
	here->died = !clean;
	if (!cairo_request_has_tasks()) {   // a task that runs on has it all
		let_go(here);
	}
}

// The code goes, in place: nothing of the app's runs any more but what a
// task left that went on after its request.
static void end(code_state *k)
{
	give(k);
	ending = true;
	zend_fiber_switch_block();
	let_go(k);
	cairo_code_closures_end(&k->closures);
	cairo_code_registered_end();
	cairo_code_extensions_end();
	cairo_code_mbstring_end();
	bool gone;
	k->kept = !cairo_code_tables_cut(&k->tables, &gone);
	table_end(&EG(included_files));
#if PHP_VERSION_ID >= 80600
	table_end(&EG(autoload_current_classnames));
#else
	table_drop(&EG(in_autoload));
#endif
	if (!k->kept) {
		zend_arena_destroy(CG(arena));
	}
	CG(arena) = NULL;
	zend_fiber_switch_unblock();
	ending = false;
	take();
	if (gone) {
		cairo_code_tables_forget_classes();
		cairo_code_closures_forget();
	}
	table_end(&k->symbols);
	mem_drop(k->directory.cwd);
	val_drop(&k->loaders);
	val_drop(&k->environment);
	cairo_code_settings_end(&k->settings);
	if (!k->kept) {
		cairo_code_tables_forget_strings(&k->tables);
	}
}

// Requests have ended, and no switch is under way.
static void sweep(void)
{
	while (libc_in(over) != NULL && here == NULL) {
		code_state *k = libc_in(over);
		end(k);
		OWN_LIBC_ONE(code_state, out);
		libc_take(out, over);
		libc_move(over, libc_at(out).next);
		if (k->kept || idle_count >= POOL_MAX) {
			cairo_code_tables_end(&k->tables);
			continue;
		}
		libc_move(libc_at(out).next, idle);
		libc_keep(idle, out);
		idle_count++;
	}
}

static const cairo_request_keeps keeps = {
	.empty = empty, .take = take, .give = give, .drop = drop, .sweep = sweep, .with_fibers = true, .holds_code = true,
};

// The thread's PHP request ends: it has its own back, and what the sets have
// of the process's memory goes. The request's memory PHP drops as a whole.
// The code of a script whose objects something of the thread still has (what
// a Once keeps by its name) goes with it: a debug build of PHP reports it.
static void request_shutdown(void)
{
	if (here != NULL) {
		take();
	}
	request_forget(here);
	code_slot *lists[] = {&live, &over, &idle};
	for (int i = 0; i < 3; i++) {
		while (libc_in(*lists[i]) != NULL) {
			OWN_LIBC_ONE(code_state, out);
			libc_take(out, *lists[i]);
			libc_move(*lists[i], libc_at(out).next);
			cairo_code_mbstring_cut(&libc_at(out).mbstring);
			cairo_code_tables_end(&libc_at(out).tables);
		}
	}
	idle_count = under_way = uncollected = 0;
	cairo_code_mbstring_shutdown();
	cairo_code_tables_shutdown();
}

static const zend_function_entry functions[] = {
	PHP_FE(cairo_code_begin, arginfo_none)
	PHP_FE(cairo_code_finish, arginfo_finish)
	PHP_FE_END
};

static void startup(void)
{
	cairo_code_loaders_startup();
	cairo_code_registered_startup();
	cairo_code_extensions_startup();
	cairo_code_mbstring_startup();
}

const cairo_extension cairo_code_state = {
	.startup = startup,
	.request_shutdown = request_shutdown,
	.functions = functions,
	.request_keeps = &keeps,
};
