#ifndef CAIRO_SIGNALS_H
#define CAIRO_SIGNALS_H

#include "extension.h"

// Signals for the scripts of `cairo php` (signals.c); signals.go adds it to
// the SAPI module.
extern const cairo_extension cairo_signals;
extern const cairo_extension cairo_pcntl_waits;   // pcntl_wait.c

// Called by Go for a signal that os/signal gave it: brings it to the
// script's thread. Returns 0 when the script no longer handles the signal,
// and 1 as well once the script is over: then the signal is dropped.
int cairo_signal_deliver(int signo);

// Interrupts the script's thread again while a signal still waits for one of
// its fibers, and ends the system call it may be in when with_kick says so.
// Returns 0 when no signal waits.
int cairo_signals_ask_again(int with_kick);

#endif
