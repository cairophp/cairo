#ifndef CAIRO_CHANNEL_WAITS_H
#define CAIRO_CHANNEL_WAITS_H

#include <stdbool.h>
#include <stdint.h>

#include <php.h>

// A wait on a channel, for the two files that make one: channel.c for
// recv() and send(), select.c for the cases of a select(). Its names are
// short: it is included by those two alone, after PHP's headers.

typedef struct cairo_channel cairo_channel;

// One wait on a channel: a fiber parked in recv() or send(), or one case of
// a select() that waits. In the request's memory and not on the stack of
// the fiber that waits, where a wait of parked.c is: a channel lists it,
// and PHP code can reach a channel after a fatal error has taken the stacks
// of the fibers that waited on it. A channel takes a wait off its list and
// never frees one: that is its fiber's to do when it runs again.
typedef struct node {
	struct node *next, *prev;
	zend_long id;        // its fiber's wait (cairo_park_fiber())
	zval value;          // what a sender gives; for a receiver, what it was given
	uint8_t state;
	bool went;           // of the first case of a select(): one of its cases went
	struct node *first;  // of a case of a select(): its first case; NULL for recv() and send()
} node;

// A wait is listed; off its list with what it waited for; off it because
// the channel was closed; off it for nothing, a case of a select() that
// went with another case before its fiber ran.
enum { WAITING, DONE, CLOSED, PASSED };

// What a receive or a send that does not wait came to: a value went; the
// channel is closed; nothing can go now; an exception was thrown.
enum { GONE, SHUT, WAIT, THREW };

// The channel that value is, or NULL for any other value.
cairo_channel *cairo_channel_of(zval *value);

// Whether c is a channel that the threads share by a name: its values and
// its waits are Go's, and no wait of this thread's is listed on it.
bool cairo_channel_shared(const cairo_channel *c);

// Receives into a place that is empty if a value is there, as recv() does
// before it waits, and sends if a receiver waits or there is room, as
// send() does: GONE, SHUT (a receive alone), WAIT or THREW.
int cairo_channel_take(cairo_channel *c, zval *into);
int cairo_channel_give(cairo_channel *c, zval *value);

// Lists a wait behind those of its side of c, the senders' or the
// receivers', and takes one off that is still listed (WAITING).
void cairo_channel_list(cairo_channel *c, node *n, bool sends);
void cairo_channel_unlist(cairo_channel *c, node *n, bool sends);

// The tick of hrtime()'s clock at which c closes by itself: the deadline
// of the context that c is the done() channel of. INT64_MAX for none.
int64_t cairo_channel_closes_at(const cairo_channel *c);

// Throws Cairo\Channel\Closed.
void cairo_channel_throw_closed(void);

#endif
