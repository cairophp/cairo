// The VM's interrupt flag of each PHP thread, as other threads set it: Go
// for a deadline, the watcher of the time slices, the blocking detector, a
// signal's delivery.
//
// The flag also says something that nothing else does. PHP notes a memory
// error where it cannot raise it, sets the flag, and raises the error from
// one of two places: the VM, which clears the flag first and has not begun
// its next opcode, or zend_call_function(), in the middle of one and with
// the flag still set. What is freed as the request ends depends on which. An
// ask of another thread's between the VM's clear and the look at the flag
// made the first look like the second, and PHP then freed what the next
// opcode was to write: a value of an earlier function's, freed twice. So an
// ask says when it came after the error and found the flag clear.
#include <sched.h>
#include <stdatomic.h>
#include <php.h>

#include "cairo.h"
#include "extension.h"
#include "interrupt_flag.h"
#include "own.h"

typedef struct {
#if PHP_VERSION_ID >= 80200
	_Atomic(zend_atomic_bool *) flag;
#else
	_Atomic(volatile zend_bool *) flag;
#endif
	atomic_bool poked;   // by cairo_interrupt(): a deadline has passed
	atomic_bool busy;    // held by whoever writes through flag, and by the thread while it takes the pointer away
#ifdef ZEND_HAS_OOM
	// Both under busy.
	const volatile zend_oom_state *error;   // of the thread's memory error
	cairo_raised asked;   // what a flag that is set says of the error under way
#endif
} thread_slot;

static thread_slot slots[CAIRO_MAX_THREADS];

static bool is_thread(int tid)
{
	return tid >= 0 && tid < CAIRO_MAX_THREADS;
}

// The flag is in the thread's own globals, which the thread frees when it
// ends: another thread that has read the pointer must have written through
// it before the thread goes on to that. Held for a few instructions.
static void lock(thread_slot *slot)
{
	while (atomic_exchange(&slot->busy, true)) {
		sched_yield();
	}
}

static void unlock(thread_slot *slot)
{
	atomic_store(&slot->busy, false);
}

void cairo_interrupt_register(int tid)
{
	if (!is_thread(tid)) {
		return;
	}
	thread_slot *slot = &slots[tid];
	atomic_store(&slot->poked, false);
	lock(slot);
#ifdef ZEND_HAS_OOM
	slot->error = &EG(delayed_oom).state;
	slot->asked = CAIRO_RAISED_INSIDE;
#endif
	atomic_store(&slot->flag, &EG(vm_interrupt));
	unlock(slot);
}

void cairo_interrupt_unregister(int tid)
{
	if (is_thread(tid)) {
		lock(&slots[tid]);
		atomic_store(&slots[tid].flag, NULL);
		unlock(&slots[tid]);
	}
}

// Has thread tid run cairo_on_interrupt at its next safe point. Called from
// any thread.
void cairo_vm_interrupt(int tid)
{
	if (!is_thread(tid)) {
		return;
	}
	thread_slot *slot = &slots[tid];
	lock(slot);
#ifdef ZEND_HAS_OOM
	zend_atomic_bool *flag = atomic_load(&slot->flag);
	if (flag != NULL) {
		bool noted = *slot->error == ZEND_OOM_STATE_PENDING;
		if (!zend_atomic_bool_exchange(flag, true) && *slot->error == ZEND_OOM_STATE_PENDING) {
			slot->asked = noted ? CAIRO_RAISED_BEFORE : CAIRO_RAISED_UNKNOWN;
		}
	}
#elif PHP_VERSION_ID >= 80200
	zend_atomic_bool *flag = atomic_load(&slot->flag);
	if (flag != NULL) {
		zend_atomic_bool_store(flag, true);
	}
#else
	volatile zend_bool *flag = atomic_load(&slot->flag);
	if (flag != NULL) {
		*flag = 1;
	}
#endif
	unlock(slot);
}

// Called from any goroutine.
void cairo_interrupt(int tid)
{
	if (is_thread(tid)) {
		atomic_store(&slots[tid].poked, true);
		cairo_vm_interrupt(tid);
	}
}

bool cairo_interrupt_asked(int tid)
{
	return is_thread(tid) && atomic_exchange(&slots[tid].poked, false);
}

#ifdef ZEND_HAS_OOM
// Defined by the tests' binary alone (test/probe/late_ask.go): asks where
// another thread's ask did the harm, a moment that no test can choose.
extern void cairo_late_ask_test(int tid) __attribute__((weak));

cairo_raised cairo_error_taken(int tid)
{
	if (!is_thread(tid)) {
		bool set = zend_atomic_bool_load(&EG(vm_interrupt));
		EG(delayed_oom).state = ZEND_OOM_STATE_NONE;
		return set ? CAIRO_RAISED_INSIDE : CAIRO_RAISED_BEFORE;
	}
	if (cairo_late_ask_test != NULL) {
		cairo_late_ask_test(tid);
	}
	lock(&slots[tid]);
	cairo_raised raised = zend_atomic_bool_load(&EG(vm_interrupt)) ? slots[tid].asked : CAIRO_RAISED_BEFORE;
	slots[tid].asked = CAIRO_RAISED_INSIDE;
	EG(delayed_oom).state = ZEND_OOM_STATE_NONE;
	unlock(&slots[tid]);
	return raised;
}
#endif
