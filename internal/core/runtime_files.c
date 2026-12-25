#include <stdbool.h>

#include <php.h>
#include <php_main.h>
#include <zend_stream.h>

#include "runtime_files.h"
#include "own.h"

int cairo_runtime_run(const char *file)
{
	zend_file_handle fh;
	zend_stream_init_filename(&fh, file);
	bool ok = php_execute_script(&fh);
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
