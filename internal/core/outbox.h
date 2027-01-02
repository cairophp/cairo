#ifndef CAIRO_OUTBOX_H
#define CAIRO_OUTBOX_H

#include "queue.h"

// What the PHP threads have for Go: the answers to the calls they took, that
// they have booted, and their own end. A thread queues its message without a
// call into Go, so it needs none of Go's processors for it, and a goroutine
// collects what is queued (outbox.go). There are a few outboxes, each with
// its goroutine: with one for all threads, every answer of the server went
// through one queue and one goroutine. A thread id has the same one for the
// life of the process, so what a thread queued is taken in its order; up to
// CAIRO_OUTBOXES threads have one each, and more share them. Four, because
// 16 measured no better with 2 threads and worse with 8 and 32 (on 2 CPUs):
// a goroutine that is awake already takes what the next thread queues
// without a wake-up of its own. cairo_answer() in extension.h is what
// queues an answer. CAIRO_MSG_LENT is one whose body is a string of PHP's
// (lend.h): it is given back, and never freed as the others are.
enum { CAIRO_MSG_ANSWER = 1, CAIRO_MSG_EXIT = 2, CAIRO_MSG_READY = 3, CAIRO_MSG_LENT = 4 };

enum { CAIRO_OUTBOXES = 4 };

// The outbox of PHP thread tid, from 0 to CAIRO_OUTBOXES - 1: what the
// functions below take as box.
int cairo_outbox_of(int tid);

// Opens an outbox. Returns a descriptor that becomes readable when a thread
// queues a message while Go waits for one (cairo_outbox_wait), or -1.
int cairo_outbox_open(int box);

// All that is queued, oldest first, or NULL. The caller frees it.
cairo_msg *cairo_outbox_take(int box);

// Frees a message that a queue handed over, and a list of them. The one
// place that does: no file frees a message itself.
void cairo_msg_end(cairo_msg *m);
void cairo_msg_free(cairo_msg *list);

// Go is about to wait on the descriptor. Returns 0 when a message came in
// the meantime, and Go is to take it instead.
int cairo_outbox_wait(int box);

// A goroutine that waits for an answer looks at the queue of its thread itself for a
// moment (look.go). It first takes the place of the goroutine that waits on
// the descriptor: 1 when that one waits and the place is the caller's, 0
// when it is at work or another has its place. Until cairo_outbox_looked()
// gives the place back, the caller takes what is queued: no thread writes
// the descriptor meanwhile. A message that came just then wakes the
// goroutine whose place it was.
int cairo_outbox_look(int box);
void cairo_outbox_looked(int box);

// Where the queue begins: what is there is not NULL while a message waits.
// For the goroutine that looks, which reads it with no call.
const void *cairo_outbox_queue(int box);

// Queues answer m of PHP thread tid, which is Go's from then on.
void cairo_outbox_answer(int tid, cairo_msg *m);

// PHP thread tid has run server.php and come to its loop for the first time:
// it takes requests from now on.
void cairo_outbox_ready(int tid);

// PHP thread tid has left PHP, with this exit status (id in the message).
// The thread sends it last, so Go sees it after the thread's answers.
void cairo_outbox_exit(int tid, int status);

#endif
