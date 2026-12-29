#ifndef CAIRO_LEND_H
#define CAIRO_LEND_H

#include "queue.h"

// Large bodies that cross between Go and a PHP thread without a copy: the
// body of an answer, which Go writes to its client out of PHP's own string
// (cairo_answer_str() in extension.h), and the body of a request, which PHP
// copies out of Go's memory (cairo_inbox_lend() in loop.h).
//
// A string of PHP's is its thread's to free, and its memory goes with the
// PHP request of the thread. So the thread keeps a count of each string it
// lent until Go gives it back, and its PHP request does not end before. Go
// therefore gives a string back within moments, whatever its client does:
// it writes for as long as the client takes the bytes, and copies what is
// left once the client does not (Lent in lend.go).

// What a CAIRO_MSG_LENT (outbox.h) begins with, before the metadata; its
// blen is the body's length.
typedef struct {
	const char *at;   // the body's bytes, for Go to read
	uint32_t place;   // of the string among those the thread lent
} cairo_lent;

// Go gives back the string of answer m, which is read no more, and with it
// the message. From any thread.
void cairo_lend_back(cairo_msg *m);

// The calling PHP thread lets go of the strings that Go gave back.
void cairo_lend_collect(void);

// The PHP request of the calling thread ends: nothing is lent any more, and
// this returns once Go has given back all of it.
void cairo_lend_end(void);

#endif
