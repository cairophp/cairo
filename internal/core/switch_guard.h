#ifndef CAIRO_SWITCH_GUARD_H
#define CAIRO_SWITCH_GUARD_H

// What a fiber switch observer does that can fail with a fatal error (an
// allocation past memory_limit). PHP switches out of a fiber whose function
// has returned with no bailout address (zend_fiber_execute's zend_first_try
// is behind it), and a fatal error there ends the process
// ("Bailed out without a bailout address!"). There fn runs inside a try of
// its own: the error is kept and raised again at the next safe point of
// the code that was switched to (cairo_switch_fatal()), where it ends the
// thread's PHP as a fatal error does anywhere else. Elsewhere fn runs as it
// is, at no cost.
void cairo_switch_guarded(void (*fn)(void *), void *arg);

// From the VM's interrupt: raises a fatal error that a switch caught.
void cairo_switch_fatal(void);

// The thread's PHP request has ended: an error that a switch caught and no
// safe point raised before the end is that request's, and the next PHP
// request on the thread (classic mode) does not get it.
void cairo_switch_request_end(void);

#endif
