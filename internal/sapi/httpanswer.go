package sapi

/*
#include "http_answer.h"
#include "http_cookies.h"
*/
import "C"

// The HTTP server's half in this package (its Go half is internal/httpserver,
// which sends each request through Engine.Dispatch): the PHP files of its
// API and of how a request is answered, and the C functions that hand the
// response to Go and read a Cookie header as PHP does.
func init() {
	registerPHP("http.php")
	registerPHP("http_request.php")
	registerPHP("uploaded_file.php", `Cairo\Http\UploadedFile`)
	registerPHP("http_response.php")
	registerPHP("form.php")
	registerPHP("superglobals.php")
	registerPHP("http_adapter.php")
	registerPHP("http_answer.php")
	registerPHP("native_route.php", `Cairo\Http\GoRoute`, `Cairo\Http\RustRoute`)
	registerC(&C.cairo_http_answer)
	registerC(&C.cairo_http_cookies)
}
