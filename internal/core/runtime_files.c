#include <stdbool.h>

#include <php.h>
#include <php_main.h>
#include <SAPI.h>
#include <zend_stream.h>

#include "runtime_files.h"
#include "own.h"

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
	// PHP reports a script that exit() ended as one that failed, and a fatal
	// error or an uncaught exception sets the status to 255: a failure with
	// status 0 is exit(0), with which Symfony's front controller ends once
	// its runner returns.
	if (!ok && EG(exit_status) != 0) {
		return -1;
	}
	return EG(exit_status);
}
