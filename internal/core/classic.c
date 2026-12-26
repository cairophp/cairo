// Classic PHP: a PHP request for each request, and the scripts it runs. See
// classic.h.

#include <php.h>
#include <php_main.h>
#include <SAPI.h>
#include <zend_exceptions.h>
#include <ext/standard/basic_functions.h>
#include <ext/standard/php_filestat.h>

#include "classic.h"
#include "extension.h"
#include "fiber_local.h"
#include "fiber_output.h"
#include "fibers.h"
#include "loop.h"
#include "parked.h"
#include "sockets.h"
#include "switch_guard.h"
#include "worlds.h"
#include "own.h"

static __thread bool again;
static __thread bool checked;

// Every __thread variable of the core or an extension that points into the
// request's memory is reset here: the thread's next PHP request would
// otherwise use freed memory (see AGENTS.md, C).
void cairo_request_ended(void)
{
	cairo_fibers_request_end();
	cairo_local_request_end();
	cairo_worlds_request_end();
	cairo_switch_request_end();
	cairo_fiber_output_request_end();
	cairo_parked_request_end();
	cairo_loop_request_end();
	cairo_sockets_request_end();
	cairo_extensions_request_end();
	own_request_ended();
}

bool cairo_classic_again(void)
{
	bool a = again;
	again = false;
	return a;
}

// The thread's request is over and it was not asked to leave: once this PHP
// request has ended, a fresh one takes the thread's next request.
PHP_FUNCTION(cairo_thread_again)
{
	ZEND_PARSE_PARAMETERS_NONE();
	again = true;
}

bool cairo_classic_checked(void)
{
	return checked;
}

void cairo_classic_forget(void)
{
	checked = false;
}

PHP_FUNCTION(cairo_thread_checked)
{
	ZEND_PARSE_PARAMETERS_NONE();
	RETURN_BOOL(checked);
}

PHP_FUNCTION(cairo_thread_check_passed)
{
	ZEND_PARSE_PARAMETERS_NONE();
	checked = true;
}

// Runs fn at the bottom of the stack, as PHP runs a request's script and its
// shutdown functions: a variable the code sets outside any function is a
// global, and an exception nobody catches is reported as PHP reports it.
static void at_bottom(void (*fn)(void *), void *arg)
{
	zend_execute_data *caller = EG(current_execute_data);
	EG(current_execute_data) = NULL;
	fn(arg);
	EG(current_execute_data) = caller;
	// exit() is the end of the script, not of the request: what it wrote is
	// the answer.
	if (EG(exception) != NULL && zend_is_unwind_exit(EG(exception))) {
		zend_clear_exception();
	}
}

static void execute(void *fh)
{
	// PHP makes the script's directory the working directory while the
	// script runs, as for a request's script, and puts back the one before,
	// which cairo_run_script() set to the same: the script's shutdown
	// functions run there after a script that went elsewhere. The thread's
	// runtime file, which is under way, runs with that off (runtime_files.c).
	int options = SG(options);
	SG(options) &= ~SAPI_OPTION_NO_CHDIR;
	php_execute_script(fh);   // false for exit() too: CG(unclean_shutdown) tells a fatal error
	SG(options) = options;
}

static void shutdown_functions(void *arg)
{
	(void)arg;
	php_call_shutdown_functions();
	php_free_shutdown_functions();
}

// The script's directory becomes the working directory by the steps of
// chdir(), which php.ini can disable: only where open_basedir allows the
// directory (PHP has warned of one it refuses), so code that calls
// cairo_run_script() goes nowhere that chdir() would not take it, and what
// PHP remembers of the file it looked at last goes, because the same
// relative name is another file now.
static void enter_directory_of(const zend_string *file)
{
	char dir[MAXPATHLEN];
	if (ZSTR_LEN(file) >= sizeof(dir)) {
		return;
	}
	memcpy(dir, ZSTR_VAL(file), ZSTR_LEN(file) + 1);
	dir[zend_dirname(dir, ZSTR_LEN(file))] = '\0';
	if (php_check_open_basedir(dir) == 0 && VCWD_CHDIR(dir) == 0) {
		php_clear_stat_cache(0, NULL, 0);
	}
}

// cairo_run_script(string $file): bool
// Runs the script $file of a classic request where it is called, as PHP
// runs a request's script: in the global scope, with auto_prepend_file and
// auto_append_file, and then the functions it registered with
// register_shutdown_function(), before the request is answered (as PHP-FPM
// runs them before its output ends). exit() ends the script. Returns false
// when a fatal error ended it, which PHP has reported: the request is then
// answered with what was written, and nothing more runs in this PHP request.
// Relative includes and file names start where the script is from here on,
// as under PHP-FPM.
PHP_FUNCTION(cairo_run_script)
{
	zend_string *file;
	ZEND_PARSE_PARAMETERS_START(1, 1)
		Z_PARAM_PATH_STR(file)
	ZEND_PARSE_PARAMETERS_END();
	enter_directory_of(file);
	zend_file_handle fh;
	zend_stream_init_filename_ex(&fh, file);
	fh.primary_script = 1;
	at_bottom(execute, &fh);
	zend_destroy_file_handle(&fh);
	bool fatal = CG(unclean_shutdown);
	// PHP runs them after a fatal error too: WordPress shows its error page
	// from one.
	at_bottom(shutdown_functions, NULL);
	// The status of exit() is a script's, not the thread's.
	EG(exit_status) = 0;
	RETURN_BOOL(!fatal);
}
