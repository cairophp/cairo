#ifndef CAIRO_SYNC_SEMAPHORE_H
#define CAIRO_SYNC_SEMAPHORE_H

#include <php.h>

// Cairo\Sync\Mutex and Cairo\Sync\Semaphore in C (sync_semaphore.c): the permits
// of a semaphore, the fibers that wait for some in the order they came, and
// which task holds how many, as the methods of Cairo\Internal\SemaphoreCore
// and Cairo\Internal\MutexCore (a semaphore of one permit), which the two
// classes of sync.php extend. Both belong to the fibers of one PHP thread,
// unless they were made by a name (share()): the free permits of such a
// lock are Go's (shared_lock.go), for every thread, with the line of the
// threads that wait; this file keeps whose of the thread's tasks its permits
// are and which of them wait, and the thread has one place in Go's line, for
// the task that waited longest.
//
// A permit is the task's that took it, whoever releases it: a request
// stopped at its deadline is unwound past every finally, so a task that
// ends with permits has them released here, or a lock that a static keeps
// would stay locked for every later request of its thread.

// At module startup: declares the two classes.
void cairo_semaphore_startup(void);

// A fiber lets go of context, the Cairo\Context it was bound to: the task
// that ran under it is over, and what it still holds goes back.
void cairo_semaphore_task_ended(zend_object *context);

// The thread's PHP request is over: Go releases what it still holds of the
// locks that the threads share, so a request that a fatal error ended
// leaves none locked for the others.
void cairo_semaphore_request_end(void);

// Go calls the thread (CAIRO_EVENT_LOCK): the shared lock ref (lockRef() in
// shared_lock.go) may have permits for the tasks that wait for it here.
void cairo_semaphore_called(int64_t ref);

PHP_FUNCTION(cairo_locks_job_ended);

#endif
