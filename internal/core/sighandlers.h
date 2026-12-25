#ifndef CAIRO_SIGHANDLERS_H
#define CAIRO_SIGHANDLERS_H

// PHP's signal layer (zend_signal) installs handlers without SA_ONSTACK
// and passes signals it does not use on to the handler it replaced, which is
// Go's. Go's handlers must run on the alternate signal stack and abort
// otherwise; Go's CPU profiler (SIGPROF) hit that. Handlers keep their
// function and only gain SA_ONSTACK. Signals are process-wide, and
// zend_signal installs its handlers once (it leaves a handler that is already
// its own), so after the first PHP request startup there is nothing to change:
// the other startups, one per request in classic mode, skip the 8 reads.
void cairo_signals_onstack(void);

#endif
