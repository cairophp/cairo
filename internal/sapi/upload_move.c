// move_uploaded_file() for the uploads that the HTTP server read. PHP's own
// function moves a file of its list of the request's uploads, which is
// empty where Go read the form, and moves it from wherever PHP keeps its
// uploads: it checks the place the file goes to against open_basedir, and
// nothing of the file it wrote itself, so upload_tmp_dir need not be a
// directory that the app's code may touch. This is that function for Go's
// uploads, by the same steps. The move was PHP code before (rename(),
// copy()), which PHP checks on both sides.
//
// An upload is two answers. The runtime knows the request that asks
// (Form::isUpload()), so a request moves no upload of another. Its list is
// a PHP array, though, which code of the app could write: what is moved
// past the check must be a file that the server wrote for an upload, and
// that is Go's to say (goWroteUpload, upload_move.go), as PHP's list is C's.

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

// The file's mode is the runtime's to set, and the upload is none from now
// on (Form::moved()).
static void moved(zend_string *from, zend_string *to)
{
	OWN_ARGS(args, 2);
	val_set_str_shared(arg(args, 0), from);
	val_set_str_shared(arg(args, 1), to);
	OWN_VAL(nothing);
	own_call("Cairo\\Internal\\Form::moved", args, &nothing);
}

// PHP's own steps: a rename, and a copy where the two places are on
// different file systems, whose source is opened without the check.
static bool move(const char *from, const char *to)
{
	if (php_check_open_basedir(to)) {
		return false;
	}
	if (VCWD_RENAME(from, to) == 0) {
		return true;
	}
	if (php_copy_file_ex(from, to, STREAM_DISABLE_OPEN_BASEDIR) == SUCCESS) {
		VCWD_UNLINK(from);
		return true;
	}
	php_error_docref(NULL, E_WARNING, "Unable to move \"%s\" to \"%s\"", from, to);
	return false;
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
		moved(from, to);
	}
	if (EG(exception) == NULL) {
		ZVAL_BOOL(return_value, done);
	}
	return true;
}
