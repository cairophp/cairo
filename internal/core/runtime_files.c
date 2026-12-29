#include <stdbool.h>
#include <string.h>

#include <php.h>
#include <php_main.h>
#include <SAPI.h>
#include <zend_stream.h>

#include "extension.h"
#include "runtime_files.h"
#include "mainthread.h"
#include "own.h"

// The directory of the files, with no slash at its end. Written once, before
// PHP starts and so before any thread reads it.
static char runtime_dir[MAXPATHLEN];
static size_t runtime_dir_len;

// PHP's own way to open a file that it is about to compile.
static zend_result (*open_any)(zend_file_handle *handle);

bool cairo_runtime_dir(const char *dir)
{
	size_t len = strlen(dir);
	if (len == 0 || len >= sizeof(runtime_dir)) {
		return false;
	}
	memcpy(runtime_dir, dir, len + 1);
	runtime_dir_len = len;
	return true;
}

const char *cairo_runtime_files_dir(void)
{
	return runtime_dir;
}

// Whether name is one of the files: a name directly in their directory. A
// name with a further slash is none, so no ".." leads out of it.
static bool of_the_runtime(const zend_string *name)
{
	size_t dir = runtime_dir_len, len = ZSTR_LEN(name);
	const char *path = ZSTR_VAL(name);
	if (dir == 0 || len <= dir + 1 || path[dir] != '/' || memcmp(path, runtime_dir, dir) != 0) {
		return false;
	}
	const char *file = path + dir + 1;
	size_t n = len - dir - 1;
	return memchr(file, '/', n) == NULL && memchr(file, '\0', n) == NULL
		&& strcmp(file, ".") != 0 && strcmp(file, "..") != 0;
}

bool cairo_runtime_runs(void)
{
	const zend_string *file = zend_get_executed_filename_ex();
	return file != NULL && of_the_runtime(file);
}

// open_basedir is the admin's rule for the files that an app's code may
// touch, and the runtime's files are in a directory of the engine's own,
// outside it. PHP opens them as it opens what it trusts itself, an uploaded
// file that is being moved: without that check. Only here, where PHP opens
// a file to compile it, so the setting is as the admin wrote it and no file
// function of PHP's reaches the directory because of this. What an include
// finds there is what the engine wrote: under the setting, an app's code
// can write no file and make no link in a directory outside it.
static zend_result open_file(zend_file_handle *handle)
{
	if (handle->filename != NULL && of_the_runtime(handle->filename)) {
		return php_stream_open_for_zend_ex(handle, USE_PATH | REPORT_ERRORS | STREAM_OPEN_FOR_INCLUDE | STREAM_DISABLE_OPEN_BASEDIR);
	}
	return open_any(handle);
}

// Before opcache starts, which keeps the function it finds here for the
// files it has to compile.
void cairo_runtime_files_startup(void)
{
	if (zend_stream_open_function != NULL && open_any == NULL) {
		open_any = zend_stream_open_function;
		zend_stream_open_function = open_file;
	}
}

int cairo_runtime_run(const char *file)
{
	zend_file_handle fh;
	zend_stream_init_filename(&fh, file);
	// PHP makes the directory of a script it runs the working directory.
	// This file is Cairo's and no script of the app's, so it runs as the
	// router script of PHP's own web server does: the directory stays the
	// one the server was started in, on every thread, and a relative name
	// of the app's never finds one of Cairo's own files.
	int options = SG(options);
	SG(options) |= SAPI_OPTION_NO_CHDIR;
	bool ok = php_execute_script(&fh);
	SG(options) = options;
	zend_destroy_file_handle(&fh);
	cairo_main_ended();
	// PHP reports a script that exit() ended as one that failed, and a fatal
	// error or an uncaught exception sets the status to 255: a failure with
	// status 0 is exit(0), with which Symfony's front controller ends once
	// its runner returns.
	if (!ok && EG(exit_status) != 0 && !cairo_main_runs()) {
		return -1;
	}
	return EG(exit_status);
}
