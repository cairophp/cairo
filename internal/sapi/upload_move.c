// move_uploaded_file() for the uploads that the HTTP server read. PHP's own
// function moves a file of its list of the request's uploads, which is
// empty where Go read the form, and moves it from wherever PHP keeps its
// uploads: it checks the place the file goes to against open_basedir, and
// nothing of the file it wrote itself, so upload_tmp_dir need not be a
// directory that the app's code may touch. This is that function for Go's
// uploads, by the same steps. The move was PHP code before (rename(),
// copy()), which PHP checks on both sides. All of it is here, the mode of
// the moved file too: a PHP function that Cairo's own PHP code called for it
// is one that php.ini can disable.
//
// An upload is two answers. The runtime knows the request that asks
// (Form::isUpload()), so a request moves no upload of another. Its list is
// a PHP array, though, which code of the app could write: what is moved
// past the check must be a file that the server wrote for an upload, and
// that is Go's to say (goWroteUpload, upload_move.go), as PHP's list is C's.

#include <fcntl.h>
#include <stdio.h>
#include <string.h>
#include <sys/stat.h>
#include <unistd.h>

#include <php.h>
#include <ext/standard/file.h>
#include "upload_move.h"
#include "_cgo_export.h"
#include "own.h"

// Whether from came with the request that asks.
static bool of_this_request(zend_string *from)
{
	OWN_ARGS(args, 1);
	val_set_str_shared(arg(args, 0), from);
	OWN_VAL(answer);
	return own_call("Cairo\\Internal\\Form::isUpload", args, &answer) && Z_TYPE_P(val_of(&answer)) == IS_TRUE;
}

// The upload is none from now on (Form::moved()).
static void moved(zend_string *from)
{
	OWN_ARGS(args, 1);
	val_set_str_shared(arg(args, 0), from);
	OWN_VAL(nothing);
	own_call("Cairo\\Internal\\Form::moved", args, &nothing);
}

// The umask of the process, read and not set. PHP reads it by setting
// another for a moment (umask(077), then the one that was), which is every
// thread's meanwhile. The kernel tells it, since Linux 4.7, on the second
// line of the thread's status; only where it does not is it read PHP's way.
static mode_t umask_now(void)
{
	char status[256];
	int fd = open("/proc/thread-self/status", O_RDONLY | O_CLOEXEC);
	ssize_t n = fd < 0 ? -1 : read(fd, status, sizeof(status) - 1);
	if (fd >= 0) {
		close(fd);
	}
	if (n > 0) {
		status[n] = '\0';
		const char *line = strstr(status, "\nUmask:");
		unsigned int mask;
		if (line != NULL && sscanf(line + sizeof("\nUmask:") - 1, "%o", &mask) == 1) {
			return (mode_t)(mask & 0777);
		}
	}
	mode_t mask = umask(077);
	umask(mask);
	return mask;
}

// PHP's own steps: a rename, and a copy where the two places are on
// different file systems, whose source is opened without the check. The
// server wrote the file for itself alone: moved, it has the mode of a file
// that the app made, as PHP gives an upload it renamed.
static bool move(const char *from, const char *to)
{
	if (php_check_open_basedir(to)) {
		return false;
	}
	if (VCWD_RENAME(from, to) != 0) {
		if (php_copy_file_ex(from, to, STREAM_DISABLE_OPEN_BASEDIR) != SUCCESS) {
			php_error_docref(NULL, E_WARNING, "Unable to move \"%s\" to \"%s\"", from, to);
			return false;
		}
		VCWD_UNLINK(from);
	}
	(void)VCWD_CHMOD(to, 0666 & ~umask_now());
	return true;
}

bool cairo_upload_move(zend_string *from, zend_string *to, zval *return_value)
{
	if (!of_this_request(from)) {
		return EG(exception) != NULL;
	}
	if (!goWroteUpload(ZSTR_VAL(from), ZSTR_LEN(from))) {
		return false;
	}
	bool done = move(ZSTR_VAL(from), ZSTR_VAL(to));
	if (done) {
		moved(from);
	}
	if (EG(exception) == NULL) {
		ZVAL_BOOL(return_value, done);
	}
	return true;
}
