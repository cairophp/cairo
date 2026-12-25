#ifndef CAIRO_SWITCH_GUARD_H
#define CAIRO_SWITCH_GUARD_H

// What a fiber observer does that can end in a fatal error (an allocation
// that the memory limit refuses). PHP notes the fiber that it switches to
// before its observers run (EG(active_fiber), the fiber's caller) and takes
// the notes back once the switch has returned: an error that jumped out of
// an observer would leave the thread's own stack as the code of that fiber.
// And PHP switches out of a fiber whose function has returned with no
// bailout address at all (zend_fiber_execute's zend_first_try is behind
// it), where a fatal error ends the process ("Bailed out without a bailout
// address!"). So fn runs inside a try of its own, whichever switch it is:
// the error is kept and raised again at the next safe point of the code
// that was switched to (cairo_switch_fatal()), where it ends the thread's
// PHP as a fatal error does anywhere else. A try is a setjmp: an observer
// calls this for its step that can fail, not for what every switch does.
void cairo_switch_guarded(void (*fn)(void *), void *arg);

// From the VM's interrupt: raises a fatal error that a switch caught.
void cairo_switch_fatal(void);

// The thread's PHP request has ended: an error that a switch caught and no
// safe point raised before the end is that request's, and the next PHP
// request on the thread (classic mode) does not get it.
void cairo_switch_request_end(void);

#endif
