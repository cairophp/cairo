package sapi

/*
#include "disabled_calls.h"
*/
import "C"

import (
	_ "embed"
	"strings"

	"github.com/cairophp/cairo/internal/core"
)

// phpCalls lists the functions that Cairo's own PHP code calls and does not
// declare, a line each: the name as PHP's function table has it, a tab, and
// who calls it (scripts/php-calls.php writes it, `make stubs`, and
// test/php_calls_test.go fails when it is stale).
//
//go:embed php_calls.txt
var phpCalls string

// PHP takes a function that disable_functions names away before any PHP
// code runs, Cairo's own included: a line of the runtime that calls one then
// ends with "Call to undefined function", in whichever request first comes
// to it. So a server says at its start which of them the setting took, and
// who calls each (disabled_calls.c).
func init() {
	registerC(&C.cairo_disabled_calls)
}

//export goDisabledFunctions
func goDisabledFunctions(list *C.char) {
	for _, call := range disabledCalls(C.GoString(list), phpCalls) {
		core.Logger().Warn(`disable_functions names a function that Cairo's own PHP code calls: a call of it ends with "Call to undefined function"`,
			"function", call.function, "called by", call.by)
	}
}

type disabledCall struct{ function, by string }

// disabledCalls returns the lines of calls whose function list names, where
// list is php.ini's disable_functions. PHP splits the setting at spaces and
// commas and takes each name as it is written (zend_disable_functions()),
// so a name in capitals disables nothing and is not reported.
func disabledCalls(list, calls string) []disabledCall {
	disabled := map[string]bool{}
	for _, name := range strings.FieldsFunc(list, func(r rune) bool { return r == ' ' || r == ',' }) {
		disabled[name] = true
	}
	var found []disabledCall
	for _, line := range strings.Split(calls, "\n") {
		if function, by, ok := strings.Cut(line, "\t"); ok && disabled[function] {
			found = append(found, disabledCall{function, by})
		}
	}
	return found
}
