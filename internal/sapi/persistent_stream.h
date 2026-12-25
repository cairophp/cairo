#ifndef CAIRO_PERSISTENT_STREAM_H
#define CAIRO_PERSISTENT_STREAM_H

#include <stdbool.h>

#include <php.h>
#include <php_network.h>

// Persistent streams on a thread whose requests run at the same time
// (persistent_stream.c).

// What php_stream_xport_create() gives a transport's factory.
typedef struct {
	const char *proto;
	size_t protolen;
	const char *name;
	size_t namelen;
	const char *persistent_id;
	int options;
	int flags;
	struct timeval *timeout;
	php_stream_context *context;
} cairo_xport_args;

// The persistent client stream that php_stream_xport_create() asks a
// transport's factory for with args, already connected. make is the
// factory that makes one stream. NULL when no stream can be made, or with
// an exception thrown.
php_stream *cairo_persistent_connected(php_stream_transport_factory make, const cairo_xport_args *args STREAMS_DC);

// The connect that PHP asks of a persistent stream right after it got it
// from cairo_persistent_connected(): fills xparam with what the connect
// before the stream did and returns true. False: the stream is not
// connected and nothing was tried, so the caller connects it.
bool cairo_persistent_connect(php_stream *stream, php_netstream_data_t *sock, php_stream_xport_param *xparam);

// A fiber of this thread is inside a wait on a persistent stream from
// cairo_persistent_enter() to cairo_persistent_leave(), with a
// cairo_persistent_wait of its own stack.
typedef struct cairo_persistent_wait {
	php_stream *stream;
	struct cairo_persistent_wait *next;
} cairo_persistent_wait;

void cairo_persistent_enter(cairo_persistent_wait *wait, php_stream *stream);
void cairo_persistent_leave(cairo_persistent_wait *wait);

// Whether another fiber is inside a wait on stream: PHP gave this request
// the stream of a request that is in the middle of a question.
bool cairo_persistent_busy(const php_stream *stream);

// cairo_persistent_busy(), which also throws for the read or the write
// that is refused.
bool cairo_persistent_refused(const php_stream *stream);

// As a PHP request shuts down, once the stacks of its fibers are freed: the
// waits were on them (the stacks_freed of a cairo_extension).
void cairo_persistent_stacks_freed(void);

// After request shutdown: what is kept here was the PHP request's.
void cairo_persistent_request_end(void);

#endif
