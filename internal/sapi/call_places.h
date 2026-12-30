#ifndef CAIRO_CALL_PLACES_H
#define CAIRO_CALL_PLACES_H

#include <php.h>
#include <ext/random/php_random.h>
#include <ext/standard/basic_functions.h>

#include "extension.h"
#include "own.h"

// What some of PHP's functions keep from one call to the next, once for the
// thread: the text that strtok() cuts and how far it is, the response headers
// of the last http:// stream (http_get_last_response_headers()), what
// output_add_rewrite_var() and a session's id add to forms and links, the
// directory that readdir() reads when it is given none, and the seed of
// mt_srand(). With another request's code between two calls, one visitor's
// text or token was in another's page. They move with the last errors of
// calls (last_errors.h), at the same switches and in the same state.
//
// Not kept but dropped where another request goes on: what PHP remembers of
// the file it looked at last. Under PHP-FPM it ends with the request, and a
// thread that answers for days would never see that the file has gone.
LIBC_SLOT(php_random_status_state_mt19937, cairo_mt_state);

typedef struct {
	str_slot tok;
	size_t tok_at, tok_len;   // tok_at: where the next call begins
	zval http_headers;
	zval directory;
	url_adapt_state_ex_t of_output, of_session;   // without their tags, which are the thread's
	cairo_mt_state seeded;    // none: the request did not seed
} cairo_call_places;

// The thread has none of it.
bool cairo_call_places_empty(void);

// Moves the thread's into p, which is all zero. A seed for which there is no
// memory is lost: the generator then seeds itself, as without one.
void cairo_call_places_take(cairo_call_places *p);

// And back, in place of what the thread has.
void cairo_call_places_give(cairo_call_places *p);

// Lets go of what p holds; without request_memory (after a fatal error) only
// of what PHP does not drop itself.
void cairo_call_places_drop(cairo_call_places *p, bool request_memory);

// Lets go of the thread's.
void cairo_call_places_forget(void);

extern const cairo_extension cairo_call_places_extension;

#endif
