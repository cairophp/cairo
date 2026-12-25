package probe

// The signals whose handler would run on the stack of whatever thread it
// lands on, for test/sighandlers_test.go. Go runs code on stacks of a few
// kilobytes, so every handler of the process has to ask for the signal stack
// (SA_ONSTACK), and nothing but the process itself can say what its handlers
// ask for.

/*
#include <signal.h>

// A bit for each of the signals 1 to 31 that has a handler without
// SA_ONSTACK. The realtime signals are left out: their handlers are the C
// library's and PHP's own timer's, each for one thread.
static unsigned int cairo_handlers_off_stack(void)
{
	unsigned int off = 0;
	for (int signo = 1; signo < 32; signo++) {
		struct sigaction sa;
		if (sigaction(signo, NULL, &sa) != 0 || sa.sa_handler == SIG_DFL || sa.sa_handler == SIG_IGN) {
			continue;
		}
		if (!(sa.sa_flags & SA_ONSTACK)) {
			off |= 1u << signo;
		}
	}
	return off;
}
*/
import "C"

import "github.com/cairophp/cairo"

func init() {
	cairo.QuickFunc("probe.handlers_off_stack", func(struct{}) ([]int, error) {
		signals := []int{}
		for off, signo := uint(C.cairo_handlers_off_stack()), 0; off != 0; off, signo = off>>1, signo+1 {
			if off&1 != 0 {
				signals = append(signals, signo)
			}
		}
		return signals, nil
	})
}
