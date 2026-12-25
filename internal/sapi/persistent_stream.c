// Persistent streams on a thread whose requests run at the same time.
//
// PHP keeps a persistent stream (pfsockopen(), STREAM_CLIENT_PERSISTENT, a
// client's "persistent" option, a pconnect() of an extension) in a list of
// its thread, under the id it was opened with, and hands it to whoever
// opens that id again. Under PHP-FPM that is the next request. Here the
// requests of a thread run at the same time, and two things follow.
//
// The stream is in the list from the moment it is made, before it is
// connected. A connect that parks its fiber lets another request find the
// stream half made: PHP takes a stream with no socket for a dead one and
// frees it, under the fiber that connects it. So the connection is made
// first, on a stream of the fiber's own that nobody else can find, and the
// persistent stream is made with it (cairo_persistent_connected()): it is
// never in the list without its socket.
//
// And two requests that hold the one stream each read what the server
// answers the other. While a fiber waits inside a read or a write of a
// persistent stream, the stream is busy: a read or a write of another fiber
// is refused before it touches the socket, and PHP is told that the stream
// is alive, so that it frees nothing under the fiber that waits.

#include <php.h>
#include <php_network.h>
#include <ext/spl/spl_exceptions.h>
#include <zend_exceptions.h>

#include "extension.h"
#include "persistent_stream.h"

// The connect that failed before the stream was made, kept for the connect
// that PHP asks of the stream right after (no fiber runs in between).
static __thread struct {
	php_stream *stream;
	zend_string *error;
	int code;
} failed;

// The waits that fibers of this thread are inside, each on its fiber's stack.
static __thread cairo_persistent_wait *waits;

static void forget_failed(void)
{
	if (failed.error != NULL) {
		zend_string_release(failed.error);
	}
	failed.stream = NULL;
	failed.error = NULL;
	failed.code = 0;
}

php_stream *cairo_persistent_connected(php_stream_transport_factory make, const cairo_xport_args *a STREAMS_DC)
{
	php_stream *own = make(a->proto, a->protolen, a->name, a->namelen, NULL, a->options, a->flags, a->timeout,
		a->context STREAMS_REL_CC);
	if (own == NULL) {
		return NULL;
	}
	zend_string *error = NULL;
	int code = 0;
	php_stream_context_set(own, a->context);
	php_stream_xport_connect(own, a->name, a->namelen, 0, a->timeout, &error, &code);
	php_stream_context_set(own, NULL);   // a stream that is freed gives its context back to nobody
	php_stream *stream = NULL;
	if (EG(exception) == NULL && php_stream_from_persistent_id(a->persistent_id, &stream) == PHP_STREAM_PERSISTENT_SUCCESS) {
		// Another request opened the id meanwhile: this one gets that
		// stream, as it would have a moment later. PHP sets its path anew.
		if (stream->orig_path != NULL) {
			pefree(stream->orig_path, 1);
			stream->orig_path = NULL;
		}
	} else if (EG(exception) == NULL) {
		stream = make(a->proto, a->protolen, a->name, a->namelen, a->persistent_id, a->options, a->flags, a->timeout,
			a->context STREAMS_REL_CC);
	}
	php_netstream_data_t *from = own->abstract, *to = stream != NULL ? stream->abstract : NULL;
	if (to != NULL && to->socket == -1 && from->socket != -1) {
		to->socket = from->socket;
		from->socket = -1;
	} else if (to != NULL && to->socket == -1) {
		forget_failed();
		failed.stream = stream;
		failed.error = error;
		failed.code = code;
		error = NULL;
	}
	if (error != NULL) {
		zend_string_release(error);
	}
	php_stream_close(own);
	return stream;
}

bool cairo_persistent_connect(php_stream *stream, php_netstream_data_t *sock, php_stream_xport_param *xparam)
{
	if (sock != NULL && sock->socket != -1) {
		xparam->outputs.returncode = 0;
		xparam->outputs.error_code = 0;
		return true;
	}
	if (failed.stream != stream) {
		return false;
	}
	xparam->outputs.returncode = -1;
	xparam->outputs.error_code = failed.code;
	if (xparam->want_errortext) {
		xparam->outputs.error_text = failed.error;
		failed.error = NULL;
	}
	forget_failed();
	return true;
}

void cairo_persistent_enter(cairo_persistent_wait *wait, php_stream *stream)
{
	wait->stream = stream;
	wait->next = waits;
	waits = wait;
}

void cairo_persistent_leave(cairo_persistent_wait *wait)
{
	for (cairo_persistent_wait **at = &waits; *at != NULL; at = &(*at)->next) {
		if (*at == wait) {
			*at = wait->next;
			return;
		}
	}
}

bool cairo_persistent_busy(const php_stream *stream)
{
	for (const cairo_persistent_wait *wait = waits; wait != NULL; wait = wait->next) {
		if (wait->stream == stream) {
			return true;
		}
	}
	return false;
}

bool cairo_persistent_refused(const php_stream *stream)
{
	if (!cairo_persistent_busy(stream)) {
		// What this fiber begins on the stream, it ends in a later call (a
		// question, then the read of its answer): no time slice ends
		// between the two and lets another request use the stream.
		cairo_fiber_keeps_turn();
		return false;
	}
	if (EG(exception) == NULL) {
		zend_throw_exception(spl_ce_RuntimeException,
			"persistent stream is in use by another fiber: PHP has one for all requests of a thread", 0);
	}
	return true;
}

void cairo_persistent_stacks_freed(void)
{
	waits = NULL;
}

void cairo_persistent_request_end(void)
{
	failed.stream = NULL;
	failed.error = NULL;   // the request's memory, which is gone
	waits = NULL;          // on the stacks of the request's fibers
}
