package sapi

/*
#include <stddef.h>

typedef const char cairo_upload_path;
*/
import "C"

import (
	"unsafe"

	"github.com/cairophp/cairo/internal/httpserver"
)

// The longest name a file of the server's can have: PATH_MAX.
const maxUploadPath = 4096

// goWroteUpload says whether the n bytes at path name a temporary file
// that the HTTP server wrote for an upload of a request in flight, for
// move_uploaded_file() (upload_move.c): 1, or 0.
//
//export goWroteUpload
func goWroteUpload(path *C.cairo_upload_path, n C.size_t) C.int {
	if n == 0 || n > maxUploadPath {
		return 0
	}
	if httpserver.WroteUpload(C.GoStringN((*C.char)(unsafe.Pointer(path)), C.int(n))) {
		return 1
	}
	return 0
}
