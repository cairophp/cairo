#include <signal.h>
#include <stdatomic.h>
#include <stdbool.h>
#include <stddef.h>

#include <php.h>

#include "sighandlers.h"
#include "own.h"

void cairo_signals_onstack(void)
{
	static atomic_bool done;
	if (atomic_load_explicit(&done, memory_order_acquire)) {
		return;
	}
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
	atomic_store_explicit(&done, true, memory_order_release);
}
