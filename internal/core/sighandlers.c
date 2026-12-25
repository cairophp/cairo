#include <signal.h>
#include <stddef.h>

#include <php.h>

#include "sighandlers.h"
#include "own.h"

void cairo_signals_leave(void)
{
#ifdef ZEND_SIGNALS
	// As opcache has it for the request of its preloading: no handler is
	// installed as a request starts (zend_signal_activate()), and none is
	// looked for as it ends (zend.signal_check, on in a debug build of PHP).
	SIGG(reset) = 0;
	SIGG(check) = 0;
#endif
}

void cairo_signals_onstack(void)
{
	static const int sigs[] = {SIGPROF, SIGHUP, SIGINT, SIGQUIT, SIGTERM, SIGUSR1, SIGUSR2, SIGALRM};
	for (size_t i = 0; i < sizeof(sigs) / sizeof(sigs[0]); i++) {
		struct sigaction sa;
		if (sigaction(sigs[i], NULL, &sa) != 0 || (sa.sa_flags & SA_ONSTACK)
			|| sa.sa_handler == SIG_DFL || sa.sa_handler == SIG_IGN) {
			continue;
		}
		sa.sa_flags |= SA_ONSTACK;
		sigaction(sigs[i], &sa, NULL);
	}
}
