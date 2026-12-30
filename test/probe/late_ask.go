package probe

// Another thread's interrupt in the moment between the VM's clear of its flag
// and the look at it, for test/request_memory_test.go:
// internal/core/interrupt_flag.c calls cairo_late_ask_test() where that ask
// did the harm, and only a binary with this package defines it. It asks
// every second time, so that a request ends both ways.

/*
#include <stdbool.h>

extern void cairo_vm_interrupt(int tid);

static __thread unsigned late_asks;
static __thread bool late_ask_armed;

static void cairo_late_ask_arm(bool on)
{
	late_ask_armed = on;
}

void cairo_late_ask_test(int tid)
{
	if (late_ask_armed && late_asks++ % 2 == 0) {
		cairo_vm_interrupt(tid);
	}
}
*/
import "C"

import "github.com/cairophp/cairo"

func init() {
	// On the calling thread: probe.late_ask is quick, so it runs there.
	cairo.QuickFunc("probe.late_ask", func(on struct {
		On bool `json:"on"`
	}) (bool, error) {
		C.cairo_late_ask_arm(C.bool(on.On))
		return true, nil
	})
}
