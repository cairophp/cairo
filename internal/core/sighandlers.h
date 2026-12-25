#ifndef CAIRO_SIGHANDLERS_H
#define CAIRO_SIGHANDLERS_H

// Whose handler a signal has. Go installs its handlers as the process
// starts, and each asks for the signal stack that Go gives a thread
// (SA_ONSTACK): the stack of a goroutine has no room for a handler. PHP's
// signal layer (zend_signal) puts a handler of its own in front of the one
// it finds, for seven signals and at the startup of every PHP request, with
// no SA_ONSTACK, and passes a signal on to the one it found.

// A server's thread, before its first PHP request starts: PHP installs no
// handler at this thread's request startups, so the handlers stay Go's,
// also the one that os/signal installs later (Notify() for a signal that
// the process ignored when it started, which a handler of PHP's would be put
// in front of again at the next startup). PHP's layer is for a handler that
// runs PHP's code, which it keeps out of the middle of an allocation, and a
// server has none: pcntl is left out of it, and PHP's own timer installs its
// handler itself.
void cairo_signals_leave(void);

// Once the first PHP request of the process has started: a handler that is
// there by then and asks for no signal stack keeps its function and gains
// SA_ONSTACK. For `cairo php` those are PHP's own, which pass a signal on to
// Go's, and Go's handler ends the process when it runs on another stack
// than the signal stack (Go's CPU profiler, SIGPROF, hit that). The command
// line keeps PHP's layer: a script's handlers (pcntl_signal()) are PHP's to
// run. For a server it is one that an extension installed as it started.
void cairo_signals_onstack(void);

#endif
