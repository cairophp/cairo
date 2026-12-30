// The extensions' C side, as the SAPI module sees it: a table that the
// extensions fill before the engine boots (see extension.h).

#include <php.h>

#include "extension.h"
#include "fiber_local.h"
#include "own.h"

#define CAIRO_MAX_EXTENSIONS 32

static const cairo_extension *extensions[CAIRO_MAX_EXTENSIONS];
static int extension_count;

// Those that follow the turns of the fibers, found at startup: a turn
// begins at every wake-up of a fiber, and asks no table for them.
#define CAIRO_MAX_TURNS 4
static void (*turns[CAIRO_MAX_TURNS])(struct _zend_fiber_context *to);
static int turn_count;

int cairo_extension_add(const cairo_extension *ext)
{
	if (extension_count == CAIRO_MAX_EXTENSIONS) {
		return -1;
	}
	extensions[extension_count++] = ext;
	return 0;
}

int cairo_extensions_startup(void)
{
	for (int i = 0; i < extension_count; i++) {
		const cairo_extension *ext = extensions[i];
		if (ext->startup != NULL) {
			ext->startup();
		}
		if (ext->turn != NULL) {
			if (turn_count == CAIRO_MAX_TURNS) {
				return FAILURE;
			}
			turns[turn_count++] = ext->turn;
		}
		if (ext->functions != NULL
			&& zend_register_functions(NULL, ext->functions, NULL, MODULE_PERSISTENT) == FAILURE) {
			return FAILURE;
		}
	}
	return SUCCESS;
}

void cairo_extensions_request_end(void)
{
	for (int i = 0; i < extension_count; i++) {
		if (extensions[i]->request_end != NULL) {
			extensions[i]->request_end();
		}
	}
}

void cairo_extensions_request_shutdown(void)
{
	for (int i = 0; i < extension_count; i++) {
		if (extensions[i]->request_shutdown != NULL) {
			extensions[i]->request_shutdown();
		}
		if (extensions[i]->request_keeps != NULL) {
			// It has freed the states it handed out: no request leads to one
			// while the extensions after it shut down, which can run PHP code.
			cairo_local_states_freed();
		}
	}
}

void cairo_extensions_stacks_freed(void)
{
	for (int i = 0; i < extension_count; i++) {
		if (extensions[i]->stacks_freed != NULL) {
			extensions[i]->stacks_freed();
		}
	}
}

// Stops at the first one that leaves an exception: the next would not start
// with none pending.
void cairo_extensions_interrupt(int tid)
{
	for (int i = 0; i < extension_count && EG(exception) == NULL; i++) {
		if (extensions[i]->interrupt != NULL) {
			extensions[i]->interrupt(tid);
		}
	}
}

void cairo_extensions_turn(struct _zend_fiber_context *to)
{
	for (int i = 0; i < turn_count && i < CAIRO_MAX_TURNS; i++) {
		turns[i](to);
	}
}

bool cairo_extensions_output(const char *str, size_t len)
{
	for (int i = 0; i < extension_count; i++) {
		if (extensions[i]->output != NULL && extensions[i]->output(str, len)) {
			return true;
		}
	}
	return false;
}

int cairo_extensions_request_keeps(const cairo_request_keeps **out, int max)
{
	int n = 0;
	for (int code = 1; code >= 0; code--) {   // the one that holds the code is the first
		for (int i = 0; i < extension_count && n < max; i++) {
			if (extensions[i]->request_keeps != NULL && extensions[i]->request_keeps->holds_code == (code == 1)) {
				out[n++] = extensions[i]->request_keeps;
			}
		}
	}
	return n;
}

void cairo_extensions_flush(void)
{
	for (int i = 0; i < extension_count; i++) {
		if (extensions[i]->flush != NULL) {
			extensions[i]->flush();
		}
	}
}

const cairo_cserver *cairo_extensions_cserver(void)
{
	for (int i = 0; i < extension_count; i++) {
		if (extensions[i]->cserver != NULL) {
			return extensions[i]->cserver;
		}
	}
	return NULL;
}
