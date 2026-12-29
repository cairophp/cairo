#ifndef CAIRO_LOOP_H
#define CAIRO_LOOP_H

#include <stdint.h>

#include "queue.h"

// The loop of a PHP thread: where it comes back between fibers, wakes those
// whose sockets are ready (sockets.h), takes the events Go queued for it
// and, with none and no fiber to run, sleeps (loop.c).

// What a PHP thread shares with the Go code that sends it events, one per
// thread id. Go reads it as atomics (mailbox in mailbox.go has the same
// layout), C with the __atomic builtins.
typedef struct {
	int64_t since;    // when the thread last came back to its loop, in ns of CLOCK_MONOTONIC as the times below; 0 while it sleeps
	int64_t stretch;  // a moving average of how long it runs PHP between two visits, in ns
	int64_t took;     // how many events the thread has taken out of its inbox, and
	int64_t served;   // how many of them began a call or were an offload job
	cairo_msg *next;  // the events it took and has not read yet, oldest first
	int64_t fiber;    // when it last went on from one fiber to the next without a visit
	int64_t kept;     // since when the fiber that runs computes, while it is one that gave way and went on; else 0
	int32_t handed;   // what the thread handed over since its last visit: 1 for Go (an operation, an answer), 2 for another PHP thread (a job, its result)
	// What the thread writes at every visit and what senders write share no
	// cache line, with each other or with another thread's mailbox.
	char pad[4];
	cairo_msg *inbox; // the events queued for the thread (queue.h)
	int64_t pushed;   // how many events were ever queued for it
	int32_t asleep;   // while the thread sleeps, 1 on this word or 2 in its epoll (sockets.h): the sender that takes it off wakes the thread
	int32_t waker;    // 1 + the descriptor that wakes the thread from its epoll; 0 before it has one
	int32_t lent;     // 1 while a sender or the thread has the mailbox's own message for a short event (loop.c)
	int32_t gone;     // how many of its calls have lost their caller and are not answered yet (gone.go)
	char end[32];
} cairo_mailbox;

enum { cairo_mailbox_inbox_at = offsetof(cairo_mailbox, inbox) };

cairo_mailbox *cairo_mailbox_of(int tid);

// From here on the loop tells Go how long each stretch of PHP ran and
// fibers tell it of the waits they spend on the thread: an extension asked
// for a probe per request (probe.go).
void cairo_loop_probe(void);

// How long a thread watches its inbox before it sleeps, in nanoseconds; 0,
// which it is until this is called, for not at all. Call it before the PHP
// threads start.
void cairo_loop_look(int64_t ns);

// A fiber of request starts a wait that stays on the calling thread
// (parked.h), which Go does not see. Returns what cairo_wait_ended() takes
// back when the wait is over, with what the fiber waited in (the constants
// of Waits in waits.php); 0 when requests are not probed, and then neither
// function calls Go.
int64_t cairo_wait_began(int64_t request);
void cairo_wait_ended(int64_t request, int kind, int64_t began);

// What a fiber that gives way takes along: what it has run so far (0 when
// requests are not probed) and since when it computes, in ns of CLOCK_MONOTONIC.
typedef struct {
	int64_t ran, since;
} cairo_stretch;

// A fiber of request gives way (cairo_give_way() in parked.c), which is no
// wait: its request goes on computing. cairo_loop_gave_way() returns the
// stretch it is in and cairo_loop_went_on() takes that back when the fiber
// runs again, so that the probe is told of one stretch when the fiber waits
// or answers, and dispatch of a thread that one request has kept since it
// began to compute (kept in the mailbox), as it is of one that does not
// give way.
cairo_stretch cairo_loop_gave_way(void);
void cairo_loop_went_on(int64_t request, cairo_stretch stretch);

// The calling PHP thread gave Go an answer: it looks before it sleeps, and
// when requests are probed, Go learns how long the thread ran up to here,
// before it learns of the answer.
void cairo_loop_answered(int tid);

// The calling PHP thread gave another PHP thread a job or a job's result
// (offload.c): it looks before it sleeps for what comes back, the result or
// the next job, unless such looks caught nothing lately. Two threads that
// pass short jobs back and forth so stay awake for each other, where each
// hand-over woke a thread that had just gone to sleep.
void cairo_loop_handed_thread(void);

// The calling PHP thread is about to resume a fiber that was ready
// (cairo_run_ready()). When it has run another since it left its loop, it
// notes the time in its mailbox: whoever asks how long the running code has
// kept the thread (Engine.EachBusyThread) is told of this fiber's time, not
// of all that ran since the last visit.
void cairo_loop_resumes(void);

// The calling thread runs PHP from now on without having come out of its
// loop: a program's thread, whose first fiber no event starts.
void cairo_loop_begins(void);

// What a thread finds in its inbox: an event from Go, which begins a call (a
// request) or does not, or what another PHP thread queued there, an offload
// job or the result of one (offload.h). CAIRO_EVENT_LOCK is Go calling the
// thread for a shared lock that tasks of it wait for (sync_semaphore.h),
// which the loop sees to itself: PHP gets no event of it. CAIRO_EVENT_LEAVE
// tells the thread to end once it holds nothing: the one event but a call
// that is not for a request the thread has begun.
enum { CAIRO_EVENT = 0, CAIRO_EVENT_CALL = 1, CAIRO_EVENT_JOB = 2, CAIRO_EVENT_DONE = 3, CAIRO_EVENT_LOCK = 4, CAIRO_EVENT_LEAVE = 5 };

// Queues an event (internal/wire's format, n bytes, copied) for thread tid
// and wakes the thread when it sleeps. id is the call that the event begins,
// or the request it is for, or 0. Returns -1 when there is no memory for it.
int cairo_inbox_push(int tid, int kind, int64_t id, const char *data, size_t n);

// The same for the event that begins call id, in two parts that are copied
// one behind the other: what describes the request, and its body (tn bytes,
// which may be none).
int cairo_inbox_call(int tid, int64_t id, const char *data, size_t n, const char *tail, size_t tn);

// The same with a body that is not copied: the thread reads it where it is
// when it takes the event, so its memory stays as it is until the call is
// answered, or the thread has ended and its inbox was drained.
int cairo_inbox_lend(int tid, int64_t id, const char *data, size_t n, const char *tail, size_t tn);

// The same for a message that its sender made and filled, and gives away
// here (libc_tailed_give(); the thread frees it).
void cairo_inbox_queue(int tid, cairo_msg *m);

// Takes what is queued for thread tid and it has not read out of its
// mailbox, oldest first: for a thread that has ended. The caller frees it
// (cairo_msg_free in outbox.h).
cairo_msg *cairo_inbox_drain(int tid);

// The calling thread's next call, waited for as long as it takes and taken
// as cairo_next_event() takes one, for a request that an extension serves in
// C (cserve.h). NULL when the thread is to end first: that event stays first
// in the inbox for the runtime's loop to take.
cairo_msg *cairo_loop_take_call(int tid);

// The thread tid has served the call that cairo_loop_take_call() returned:
// its event comes to its end.
void cairo_loop_call_done(int tid, cairo_msg *m);

// After request shutdown: the next PHP request of the thread holds no calls.
void cairo_loop_request_end(void);

#endif
