#ifndef CAIRO_OUTBOX_H
#define CAIRO_OUTBOX_H

#include "queue.h"

// What the PHP threads have for Go: the answers to the calls they took, that
// they have booted, and their own end. A thread queues its message without a call into Go, so it
// needs none of Go's processors for it, and one goroutine collects the
// messages of all threads (outbox.go). cairo_answer() in extension.h is what
// queues an answer. CAIRO_MSG_LENT is one whose body is a string of PHP's
// (lend.h): it is given back, and never freed as the others are.
enum { CAIRO_MSG_ANSWER = 1, CAIRO_MSG_EXIT = 2, CAIRO_MSG_READY = 3, CAIRO_MSG_LENT = 4 };

// Opens the outbox. Returns a descriptor that becomes readable when a thread
// queues a message while Go waits for one (cairo_outbox_wait), or -1.
int cairo_outbox_open(void);

// All that is queued, oldest first, or NULL. The caller frees it.
cairo_msg *cairo_outbox_take(void);

// Frees a message that a queue handed over, and a list of them. The one
// place that does: no file frees a message itself.
void cairo_msg_end(cairo_msg *m);
void cairo_msg_free(cairo_msg *list);

// Go is about to wait on the descriptor. Returns 0 when a message came in
// the meantime, and Go is to take it instead.
int cairo_outbox_wait(void);

// A goroutine that waits for an answer looks at the queue itself for a
// moment (look.go). It first takes the place of the goroutine that waits on
// the descriptor: 1 when that one waits and the place is the caller's, 0
// when it is at work or another has its place. Until cairo_outbox_looked()
// gives the place back, the caller takes what is queued: no thread writes
// the descriptor meanwhile. A message that came just then wakes the
// goroutine whose place it was.
int cairo_outbox_look(void);
void cairo_outbox_looked(void);

// Where the queue begins: what is there is not NULL while a message waits.
// For the goroutine that looks, which reads it with no call.
const void *cairo_outbox_queue(void);

// Queues answer m of PHP thread tid, which is Go's from then on.
void cairo_outbox_answer(int tid, cairo_msg *m);

// PHP thread tid has run server.php and come to its loop for the first time:
// it takes requests from now on.
void cairo_outbox_ready(int tid);

// PHP thread tid has left PHP, with this exit status (id in the message).
// The thread sends it last, so Go sees it after the thread's answers.
void cairo_outbox_exit(int tid, int status);

#endif
