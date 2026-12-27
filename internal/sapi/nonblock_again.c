// A wait that a signal of Go's ended is made again (nonblock.h).

#include <errno.h>

#include <php.h>

#include "hooks.h"
#include "nonblock.h"
#include "own.h"

__thread volatile sig_atomic_t nb_script_signals;

bool nb_again(sig_atomic_t before)
{
	if (errno != EINTR || nb_script_signals != before || tsrm_get_ls_cache() == NULL) {
		return false;
	}
	return !zend_atomic_bool_load(&EG(vm_interrupt)) && !zend_atomic_bool_load(&EG(timed_out));
}

int nb_ms_left(int timeout, int64_t until)
{
	if (timeout <= 0) {
		return timeout;
	}
	int64_t left = until - cairo_mono_ns();
	return left > 0 ? (int)((left + 999999) / 1000000) : 0;
}
