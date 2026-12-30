// What PHP keeps for a request. See request_state.h.

#include <string.h>

#include <php.h>
#include <SAPI.h>
#include <zend_exceptions.h>
#include <zend_ini.h>
#include <zend_modules.h>
#include <ext/session/php_session.h>

#include "fiber_request.h"
#include "fiber_session.h"
#include "filter_input.h"
#include "header_callback.h"
#include "http_input.h"
#include "plain_request.h"
#include "request_state.h"
#include "own.h"

// Set at module startup, before any PHP thread exists.
static zend_module_entry *session;  // PHP's session extension, where PHP has it
static zend_module_entry *rng;      // and its random extension (PHP 8.2)
static zend_string *save_handler;   // "session.save_handler"
static zend_string *default_locale; // "intl.default_locale"
static zif_handler session_start_original, set_handler_original;
static zif_handler write_close_original;
static zend_result (*session_begins)(INIT_FUNC_ARGS); // the session extension's request start
static ZEND_INI_MH((*time_limit_original));

// All of a thread, in the memory of its PHP request.
static __thread bool shared;       // its requests run side by side
static __thread bool session_due;  // the session extension's request start is to come
static __thread bool applying;     // cairo_session_begin() sets the handler again
// What session_set_save_handler() was given last: its arguments, of which
// it takes no more than these, and then empty places.
#define HANDLER_ARGS 9
REQUEST_VALS(handler, HANDLER_ARGS);

static uint32_t handler_argc(void)
{
	uint32_t n = 0;
	while (n < HANDLER_ARGS && !Z_ISUNDEF(handler[n])) {
		n++;
	}
	return n;
}

static void forget_handler(void)
{
	for (uint32_t i = 0; i < HANDLER_ARGS; i++) {
		val_drop(&handler[i]);
	}
}

// session_set_save_handler(). PHP forgets a handler as a request ends. On
// an isolated thread the code that sets it runs once, in server.php or in a
// file that the first request includes, and means every request: the
// handler is kept, and set again as each request begins.
static ZEND_NAMED_FUNCTION(set_save_handler)
{
	set_handler_original(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	if (applying || (shared && !cairo_program_runs()) || EG(exception) != NULL || Z_TYPE_P(return_value) != IS_TRUE) {
		return;
	}
	forget_handler();
	for (uint32_t i = 0; i < ZEND_NUM_ARGS() && i < HANDLER_ARGS; i++) {
		val_share(&handler[i], ZEND_CALL_ARG(execute_data, i + 1));
	}
}

// The save handler that is kept is set for the request that runs. Nothing
// without one.
static void apply_handler(void)
{
	zend_function *set = zend_hash_str_find_ptr(EG(function_table), ZEND_STRL("session_set_save_handler"));
	uint32_t argc = handler_argc();
	if (argc == 0 || set == NULL) {
		return;
	}
	OWN_VAL(ret);
	applying = true;
	zend_call_known_function(set, NULL, NULL, val_of(&ret), argc, handler, NULL);
	applying = false;
}

// session_start(). On a thread whose requests run side by side it is the
// request's own session (fiber_session.c), with the save handler that was
// set for all of them unless the request set one itself. On a program's
// thread the program's session is the program's, as a script has one.
static ZEND_NAMED_FUNCTION(session_start_alone)
{
	if (!shared || cairo_program_runs()) {
		session_start_original(INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	if (!cairo_request_begun()) {
		zend_throw_error(NULL, "session_start(): only an HTTP request has a session, for as long as it runs");
		RETURN_THROWS();
	}
	bool opened = cairo_session_is_open();
	if (!opened && !cairo_fiber_session_handled()) {
		apply_handler();
		if (EG(exception) != NULL) {
			RETURN_THROWS();
		}
	}
	session_start_original(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	cairo_fiber_session_started(opened);
}

// cairo_session_auto_start(): void
// A request has its cookies, on a thread whose requests run side by side
// and where php.ini has session.auto_start: its session starts.
static PHP_FUNCTION(cairo_session_auto_start)
{
	ZEND_PARSE_PARAMETERS_NONE();
	session_start_alone(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	RETVAL_NULL();
}

// cairo_session_handler(): ?array
// What session_set_save_handler() was given last, for a program's request
// threads; null when it was not called.
static PHP_FUNCTION(cairo_session_handler)
{
	ZEND_PARSE_PARAMETERS_NONE();
	uint32_t argc = handler_argc();
	if (argc == 0) {
		return;
	}
	array_init(return_value);
	for (uint32_t i = 0; i < argc; i++) {
		OWN_VAL(arg);
		val_share(&arg, &handler[i]);
		arr_push(return_value, &arg);
	}
}

// The extension is asked through its module entry and not by its symbols,
// which are not there where PHP loads it as a library of its own.
bool cairo_session_is_open(void)
{
	return session != NULL && !cairo_fiber_session_busy()
		&& TSRMG_BULK(*session->globals_id_ptr, php_ps_globals *)->session_status == php_session_active;
}

// cairo_session_open(): bool
// Whether the request has PHP's session open.
static PHP_FUNCTION(cairo_session_open)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_BOOL(cairo_session_is_open());
}

// cairo_session_save(): void
// The session that the request has open is written and closed, before its
// answer goes: the visitor's next request can be here as soon as they have
// the answer, and must find what this one stored. PHP-FPM has it so, whose
// answer ends once PHP's request has. $_SESSION stays readable, and code
// that runs after the answer can open the session again, as after
// session_write_close(), whose handler this is (php.ini can disable the
// function itself). Throws what the save handler threw. One that calls
// exit() ends itself and not the request, which has its page. Memory that
// runs out unwinds the stack the same way, and stays the end of the PHP
// request that it is (CG(unclean_shutdown) tells a fatal error).
static PHP_FUNCTION(cairo_session_save)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (!cairo_session_is_open() || write_close_original == NULL) {
		return;
	}
	write_close_original(INTERNAL_FUNCTION_PARAM_PASSTHRU);
	RETVAL_NULL();
	if (EG(exception) != NULL && zend_is_unwind_exit(EG(exception)) && !CG(unclean_shutdown) && !cairo_unwinding()) {
		zend_clear_exception();
	}
}

void cairo_session_save_now(void)
{
	if (!cairo_session_is_open()) {
		return;
	}
#ifdef ZEND_HAS_OOM
	if (ZEND_HAS_OOM()) {
		return;   // PHP calls no function now, and writes the session as its request shuts down
	}
#endif
	zend_function *save = zend_hash_str_find_ptr(EG(function_table), ZEND_STRL("cairo_session_save"));
	OWN_VAL(ret);
	zend_call_known_function(save, NULL, NULL, val_of(&ret), 0, NULL, NULL);
}

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_state_none, 0, 0, 0)
ZEND_END_ARG_INFO()

ZEND_BEGIN_ARG_INFO_EX(arginfo_cairo_locale_reset, 0, 0, 1)
	ZEND_ARG_INFO(0, locale)
ZEND_END_ARG_INFO()

// The session extension begins a PHP request, which starts a session where
// php.ini has session.auto_start. The PHP requests that Cairo starts for its
// threads are no visitor's, and a session of theirs would be one for all of
// a thread's requests, or a file in the store that nobody ever asks for: it
// starts with the request whose cookies are there (cairo_session_begin()).
// PHP has read a request that is served in C before it comes here, and a
// script of `cairo php` has a session as PHP gives it one.
static zend_result session_request_startup(INIT_FUNC_ARGS)
{
	php_ps_globals *ps = TSRMG_BULK(*session->globals_id_ptr, php_ps_globals *);
	if (!ps->auto_start || cairo_plain_serving() || cairo_command_line()) {
		return session_begins(INIT_FUNC_ARGS_PASSTHRU);
	}
	ps->auto_start = false;
	zend_result began = session_begins(INIT_FUNC_ARGS_PASSTHRU);
	ps->auto_start = true;
	session_due = true;
	return began;
}

// cairo_session_share(): bool
// The requests of the calling thread run side by side: from now on each
// has a session of its own. Nothing once the thread has come to its loop,
// but for a program whose servers start on its own thread. Returns whether
// a request starts its session as it begins (session.auto_start).
static PHP_FUNCTION(cairo_session_share)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (session == NULL || (cairo_loop_reached() && !cairo_program_runs())) {
		RETURN_FALSE;
	}
	shared = true;
	cairo_fiber_session_on();
	RETURN_BOOL(TSRMG_BULK(*session->globals_id_ptr, php_ps_globals *)->auto_start);
}

// cairo_request_state_end(): void
// A request of an isolated thread has ended, or the thread begins to
// serve. The session extension ends its request as it does with a PHP
// request: an open session is written and closed, and its id is forgotten.
// So is a seed of mt_srand(), as PHP forgets it, and what filter_input()
// read of the request. Throws what the session's save handler threw.
static PHP_FUNCTION(cairo_request_state_end)
{
	ZEND_PARSE_PARAMETERS_NONE();
	cairo_filter_input_end();
	cairo_http_body_end();
	cairo_header_callback_forget();
	if (rng != NULL && rng->request_startup_func != NULL) {
		rng->request_startup_func(rng->type, rng->module_number);
	}
	if (session == NULL || session->request_shutdown_func == NULL) {
		return;
	}
	session->request_shutdown_func(session->type, session->module_number);
	// "user" stands for the handler that was set, which is gone: PHP puts
	// the setting back as a request ends, and reads it as one begins.
	zend_ini_entry *entry = zend_hash_find_ptr(EG(ini_directives), save_handler);
	if (entry != NULL && entry->value != NULL && zend_string_equals_literal_ci(entry->value, "user")) {
		zend_restore_ini_entry(save_handler, ZEND_INI_STAGE_DEACTIVATE);
	}
	// A global, which outlives the session it was filled from.
	zend_hash_str_del(&EG(symbol_table), ZEND_STRL("_SESSION"));
	session_due = true;
}

// cairo_random_forget(): void
// A seed of mt_srand() is forgotten, as PHP forgets it with a request: an
// offload thread's job begins without the one a job before it set.
static PHP_FUNCTION(cairo_random_forget)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (rng != NULL && rng->request_startup_func != NULL) {
		rng->request_startup_func(rng->type, rng->module_number);
	}
}

// Whether ext/intl's default locale is locale, as ini_get() tells it.
static bool locale_is(const zend_string *locale)
{
	const zend_string *now = zend_ini_get_value(default_locale);
	return now != NULL && zend_string_equals(now, locale);
}

// cairo_locale_reset(string $locale): void
// The default locale of ext/intl is $locale again, which an offload thread
// had before its first job: a job begins with it, as a request does.
// php.ini's value first, because intl takes no empty one back, and $locale
// where php.ini's is another. Not ini_restore() and ini_set(), which
// php.ini can disable.
static PHP_FUNCTION(cairo_locale_reset)
{
	zend_string *locale;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_STR(locale)
	ZEND_PARSE_PARAMETERS_END();
	if (locale_is(locale)) {
		return;
	}
	zend_restore_ini_entry(default_locale, ZEND_INI_STAGE_RUNTIME);
	if (!locale_is(locale)) {
		zend_alter_ini_entry(default_locale, locale, ZEND_INI_USER, ZEND_INI_STAGE_RUNTIME);
	}
}

// cairo_session_begin(): void
// A request begins that may use PHP's session, and has its cookies: the
// session extension begins its request, as it does once PHP has read a
// request (session.auto_start starts a session here). In classic mode that
// is due where session.auto_start is on: the PHP request began without.
static PHP_FUNCTION(cairo_session_begin)
{
	ZEND_PARSE_PARAMETERS_NONE();
	if (!session_due) {
		return;
	}
	session_due = false;
	if (cairo_session_is_open()) {
		return;   // server.php of a classic app opened one
	}
	// Before the extension's request start: session.auto_start must find
	// the handler. Without it the start reads the setting, which stands for
	// the handler by then.
	apply_handler();
	if (session_begins != NULL && EG(exception) == NULL) {
		session_begins(session->type, session->module_number);
	}
}

static const zend_function_entry state_functions[] = {
	PHP_FE(cairo_session_share, arginfo_cairo_state_none)
	PHP_FE(cairo_session_auto_start, arginfo_cairo_state_none)
	PHP_FE(cairo_request_state_end, arginfo_cairo_state_none)
	PHP_FE(cairo_session_begin, arginfo_cairo_state_none)
	PHP_FE(cairo_session_handler, arginfo_cairo_state_none)
	PHP_FE(cairo_session_open, arginfo_cairo_state_none)
	PHP_FE(cairo_session_save, arginfo_cairo_state_none)
	PHP_FE(cairo_random_forget, arginfo_cairo_state_none)
	PHP_FE(cairo_locale_reset, arginfo_cairo_locale_reset)
	PHP_FE_END
};

// max_execution_time, which set_time_limit() sets too. PHP's timer ends the
// PHP request with a fatal error. Where that request is the thread's, the
// timer would go off in whatever request the thread serves by then, and end
// the thread with all it holds. No limit (0) is what the thread has. A
// program's limit is the program's, as a script's is.
static ZEND_INI_MH(time_limit)
{
	if (stage == ZEND_INI_STAGE_RUNTIME && cairo_thread_id() >= 0 && !cairo_request_is_php() && !cairo_program_runs()
		&& ZEND_STRTOL(ZSTR_VAL(new_value), NULL, 10) != 0) {
		return FAILURE;
	}
	return time_limit_original(entry, new_value, mh_arg1, mh_arg2, mh_arg3, stage);
}

static void swap(const char *name, zif_handler with, zif_handler *original)
{
	zend_function *fn = zend_hash_str_find_ptr(CG(function_table), name, strlen(name));
	if (fn != NULL && fn->type == ZEND_INTERNAL_FUNCTION) {
		*original = fn->internal_function.handler;
		fn->internal_function.handler = with;
	}
}

// Before any PHP thread copies the function table and the ini settings.
static void state_startup(void)
{
	rng = zend_hash_str_find_ptr(&module_registry, ZEND_STRL("random"));
	default_locale = zend_string_init_interned(ZEND_STRL("intl.default_locale"), true);
	session = zend_hash_str_find_ptr(&module_registry, ZEND_STRL("session"));
	if (session != NULL) {
		save_handler = zend_string_init_interned(ZEND_STRL("session.save_handler"), true);
		swap("session_start", session_start_alone, &session_start_original);
		swap("session_set_save_handler", set_save_handler, &set_handler_original);
		zend_function *write_close = zend_hash_str_find_ptr(CG(function_table), ZEND_STRL("session_write_close"));
		write_close_original = write_close != NULL ? write_close->internal_function.handler : NULL;
		session_begins = session->request_startup_func;
		if (session_begins != NULL && session->globals_id_ptr != NULL) {
			session->request_startup_func = session_request_startup;
		}
	}
	// `cairo php` runs a script as PHP does: its time limit is the script's.
	zend_ini_entry *limit = cairo_command_line() ? NULL
		: zend_hash_str_find_ptr(EG(ini_directives), ZEND_STRL("max_execution_time"));
	if (limit != NULL && limit->on_modify != NULL) {
		time_limit_original = limit->on_modify;
		limit->on_modify = time_limit;
	}
}

static void state_request_end(void)
{
	shared = session_due = applying = false;
}

const cairo_extension cairo_request_state = {
	.startup = state_startup,
	.request_shutdown = forget_handler,
	.request_end = state_request_end,
	.functions = state_functions,
};
