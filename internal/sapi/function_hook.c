// Runtime hooks: PHP functions whose handlers Cairo swaps.
//
// Cairo swaps the handlers of PHP's blocking sleep functions. Inside a fiber,
// the new handler asks the PHP runtime (Cairo\Internal\Hooks::sleep) to
// suspend the fiber until its time is up; PHP fibers are stackful, so
// the fiber can suspend from inside this C function. Outside a fiber, or when
// the runtime declines (hooks off, offload thread, a fiber Cairo did not
// start), the original handler runs and blocks as usual.

#include <errno.h>
#include <php.h>
#include <php_network.h>
#include "hooks.h"
#include "upload_move.h"
#include "umask_hook.h"
#include "own.h"

enum {
	HOOK_SLEEP, HOOK_USLEEP, HOOK_NANOSLEEP, HOOK_GETHOSTBYNAME, HOOK_GETHOSTBYNAMEL,
	HOOK_IS_UPLOADED_FILE, HOOK_MOVE_UPLOADED_FILE, HOOK_UMASK, HOOK_COUNT
};

static const char *hook_names[HOOK_COUNT] = {
	"sleep", "usleep", "time_nanosleep", "gethostbyname", "gethostbynamel",
	"is_uploaded_file", "move_uploaded_file", "umask",
};
static zif_handler hook_originals[HOOK_COUNT];

// A sleep that no fiber can be parked for: of a classic request on its
// thread's own stack, or in a fiber that the app made (new Fiber). One that
// would last past the request's deadline ends there, with
// Context\DeadlineExceeded. Returns as cairo_hooked_sleep() does.
static int sleep_on_stack(double seconds)
{
	int64_t at = cairo_stack_deadline();
	if (at == 0 || seconds * 1e9 < (double)(at - cairo_mono_ns())) {
		return 0;
	}
	struct timespec until = {.tv_sec = at / 1000000000, .tv_nsec = at % 1000000000};
	while (clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &until, NULL) == EINTR) {
	}
	cairo_throw_deadline();
	return 1;
}

// Returns 1 when the runtime slept for us (or threw), 0 to fall back.
static int cairo_hooked_sleep(double seconds)
{
	if (!cairo_fiber_parks()) {
		return sleep_on_stack(seconds);
	}
	OWN_ARGS(args, 1);
	ZVAL_DOUBLE(arg(args, 0), seconds);
	OWN_VAL(retval);
	if (!own_call("Cairo\\Internal\\Hooks::sleep", args, &retval)) {
		return EG(exception) != NULL;
	}
	return zend_is_true(val_of(&retval));
}

// The original function reads its arguments again. One that PHP converted (a
// float, a numeric string, a bool, null) is the integer from here on, so a
// notice that PHP gave with the conversion is given once.
static void read_as(zval *arg, zend_long value)
{
	if (Z_TYPE_P(arg) == IS_LONG) {
		return;
	}
	OWN_VAL(was);
	val_move(&was, arg);
	ZVAL_LONG(arg, value);
}

// Each hook reads its arguments as PHP's function does (the same macros), so
// by the mode of the calling file and with PHP's own errors: a time that PHP
// converts suspends the fiber as an integer does.
static ZEND_NAMED_FUNCTION(cairo_hook_sleep)
{
	zend_long seconds;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(seconds)
	ZEND_PARSE_PARAMETERS_END();
	if (seconds >= 0 && cairo_hooked_sleep((double)seconds)) {
		if (EG(exception) == NULL) {
			RETVAL_LONG(0);
		}
		return;
	}
	read_as(ZEND_CALL_ARG(execute_data, 1), seconds);
	hook_originals[HOOK_SLEEP](INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

static ZEND_NAMED_FUNCTION(cairo_hook_usleep)
{
	zend_long us;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_LONG(us)
	ZEND_PARSE_PARAMETERS_END();
	if (us >= 0 && cairo_hooked_sleep((double)us / 1e6)) {
		return;
	}
	read_as(ZEND_CALL_ARG(execute_data, 1), us);
	hook_originals[HOOK_USLEEP](INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

static ZEND_NAMED_FUNCTION(cairo_hook_nanosleep)
{
	zend_long s, ns;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_LONG(s)
		Z_PARAM_LONG(ns)
	ZEND_PARSE_PARAMETERS_END();
	if (s >= 0 && ns >= 0 && ns <= 999999999 && cairo_hooked_sleep((double)s + (double)ns / 1e9)) {
		if (EG(exception) == NULL) {
			RETVAL_TRUE;
		}
		return;
	}
	read_as(ZEND_CALL_ARG(execute_data, 1), s);
	read_as(ZEND_CALL_ARG(execute_data, 2), ns);
	hook_originals[HOOK_NANOSLEEP](INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

// Makes z a value that nobody else holds: the result of a function that
// PHP's optimizer has down as returning a new value (@refcount 1 in PHP's
// stubs: gethostbyname(), gethostbynamel()). Code that the JIT compiled
// frees such a result without looking at its count, and what the runtime
// returned can be held elsewhere: the answer of the lookup by its event, the
// name itself by its caller.
static void alone(zval *z)
{
	if (Z_TYPE_P(z) == IS_ARRAY) {
		SEPARATE_ARRAY(z);
	} else if (Z_TYPE_P(z) == IS_STRING && Z_REFCOUNTED_P(z) && Z_REFCOUNT_P(z) > 1) {
		OWN_VAL(held);
		val_move(&held, z);
		ZVAL_STRINGL(z, Z_STRVAL_P(val_of(&held)), Z_STRLEN_P(val_of(&held)));
	}
}

// Forwards a call to Cairo\Internal\Hooks::<name>(...$args), with the
// arguments as the call's frame has them: a hook reads them first, as PHP's
// function does, and what PHP converted to a string is that string in the
// frame from then on. A null result means the runtime declined, and the
// original function runs instead.
static int forward(const char *method, zend_execute_data *execute_data, zval *return_value)
{
	char name[96];
	snprintf(name, sizeof(name), "Cairo\\Internal\\Hooks::%s", method);
	OWN_VAL(fname);
	ZVAL_STRING(val_of(&fname), name);
	OWN_VAL(retval);
	uint32_t argc = ZEND_NUM_ARGS();
	int rc = call_user_function(NULL, NULL, val_of(&fname), val_of(&retval), argc, argc ? ZEND_CALL_ARG(execute_data, 1) : NULL);
	if (EG(exception) != NULL) {
		return 1;
	}
	if (rc != SUCCESS || Z_TYPE_P(val_of(&retval)) == IS_NULL || Z_TYPE_P(val_of(&retval)) == IS_UNDEF) {
		return 0;
	}
	alone(val_of(&retval));
	val_move(return_value, &retval);
	return 1;
}

// A lookup inside a fiber is the runtime's, which waits for it in Go. The
// name is read as PHP's two functions read it: a path, so PHP converts what
// it converts for a string and refuses a NUL byte. A name longer than a
// host's can be is PHP's to refuse, with its warning.
static void lookup(const char *method, int original, INTERNAL_FUNCTION_PARAMETERS)
{
	if (EG(active_fiber) != NULL) {
		zend_string *host;
		ZEND_PARSE_PARAMETERS_START(1, 1)
			Z_PARAM_PATH_STR(host)
		ZEND_PARSE_PARAMETERS_END();
		if (ZSTR_LEN(host) <= MAXFQDNLEN && forward(method, execute_data, return_value)) {
			return;
		}
	}
	hook_originals[original](INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

static ZEND_NAMED_FUNCTION(cairo_hook_gethostbyname)
{
	lookup("gethostbyname", HOOK_GETHOSTBYNAME, INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

static ZEND_NAMED_FUNCTION(cairo_hook_gethostbynamel)
{
	lookup("gethostbynamel", HOOK_GETHOSTBYNAMEL, INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

// Uploads are parsed by Go, so PHP's own list of uploaded files is empty:
// the two functions ask about Cairo's uploads first, is_uploaded_file() the
// runtime and move_uploaded_file() upload_move.c, which moves one. Those
// are a request's wherever it runs, on its thread's own stack too (classic
// mode). Where Cairo parsed none (Cairo\Internal\Form is not loaded), the
// uploads are PHP's own.
static bool cairo_parsed_uploads(void)
{
	return zend_hash_str_exists(EG(class_table), "cairo\\internal\\form", sizeof("cairo\\internal\\form") - 1);
}

// The name of the uploaded file as move_uploaded_file() reads it: a path from
// PHP 8.5 on, any string before.
#if PHP_VERSION_ID >= 80500
#define Z_PARAM_UPLOADED_STR(dest) Z_PARAM_PATH_STR(dest)
#else
#define Z_PARAM_UPLOADED_STR(dest) Z_PARAM_STR(dest)
#endif

static ZEND_NAMED_FUNCTION(cairo_hook_is_uploaded_file)
{
	if (cairo_parsed_uploads()) {
		zend_string *path;
		ZEND_PARSE_PARAMETERS_START(1, 1)
			Z_PARAM_PATH_STR(path)
		ZEND_PARSE_PARAMETERS_END();
		if (forward("isUploadedFile", execute_data, return_value)) {
			return;
		}
	}
	hook_originals[HOOK_IS_UPLOADED_FILE](INTERNAL_FUNCTION_PARAM_PASSTHRU);
}

// A request with no upload of either kind gets PHP's own answer, which is
// false before it reads its arguments. An upload that PHP read itself is
// moved here too (cairo_upload_move_own()): PHP's function reads the umask by
// setting another for a moment.
static ZEND_NAMED_FUNCTION(cairo_hook_move_uploaded_file)
{
	bool parsed = cairo_parsed_uploads();
	if (!parsed && SG(rfc1867_uploaded_files) == NULL) {
		hook_originals[HOOK_MOVE_UPLOADED_FILE](INTERNAL_FUNCTION_PARAM_PASSTHRU);
		return;
	}
	zend_string *from, *to;
	ZEND_PARSE_PARAMETERS_START(2, 2)
		Z_PARAM_UPLOADED_STR(from)
		Z_PARAM_PATH_STR(to)
	ZEND_PARSE_PARAMETERS_END();
	if (parsed && cairo_upload_move(from, to, return_value)) {
		return;
	}
	cairo_upload_move_own(from, to, return_value);
}

static const zif_handler hook_handlers[HOOK_COUNT] = {
	cairo_hook_sleep, cairo_hook_usleep, cairo_hook_nanosleep,
	cairo_hook_gethostbyname, cairo_hook_gethostbynamel,
	cairo_hook_is_uploaded_file, cairo_hook_move_uploaded_file, cairo_hook_umask,
};

// Installs the hooks at module startup, before any worker thread copies the
// function table.
static void cairo_hook_functions(void)
{
	for (int i = 0; i < HOOK_COUNT; i++) {
		zend_function *fn = zend_hash_str_find_ptr(CG(function_table), hook_names[i], strlen(hook_names[i]));
		if (fn != NULL && fn->type == ZEND_INTERNAL_FUNCTION) {
			hook_originals[i] = fn->internal_function.handler;
			fn->internal_function.handler = hook_handlers[i];
		}
	}
}

const cairo_extension cairo_function_hooks = {.startup = cairo_hook_functions};
