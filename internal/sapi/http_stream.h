#ifndef CAIRO_HTTP_STREAM_H
#define CAIRO_HTTP_STREAM_H

#include <stdbool.h>

#include <php.h>

#include "extension.h"

// The streamed answer of an HTTP request, on its way from PHP to Go:
// cairo_http_send(), which Cairo\Http\Stream queues each piece with, and
// what a fiber writes with echo while its request is answered that way
// (http_stream.c). httpstream.go adds it to the SAPI module.
extern const cairo_extension cairo_http_stream;

// Whether the running handler's output is being taken: in fiber mode, that
// it wrote something.
bool cairo_http_wrote(void);

// Ends the page that the running handler has written so far and puts it in
// *text (a string); false when there is none.
bool cairo_http_page_end(zval *text);

#endif
