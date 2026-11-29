package sapi

/*
#include "nonblock.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"time"

	"github.com/cairophp/cairo/internal/core"
)

// PROTOTYPE: the waits of any listed extension suspend only its fiber
// (nonblock.c); the list is nonblocking.php's and App::nonBlocking()'s.
func init() {
	registerC(&C.cairo_nonblock)
	registerPHP("nonblocking.php")
	core.RegisterFiberOp("handoff", opHandOff)
}

// opHandOff makes the system call a fiber left for Go (a file lock, a
// sync: a wait with no descriptor to watch) on this goroutine's thread. The
// fiber's buffers are on its stack, so the call is made whatever became of
// the context: the fiber runs again only once this returns.
func opHandOff(_ context.Context, payload []byte) (any, string) {
	var req struct {
		Ticket uint64 `json:"ticket"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, err.Error()
	}
	C.cairo_nb_run(C.uint64_t(req.Ticket))
	return true, ""
}

var blockedLogged logOnce

// goNonblockBlocked is App::detectBlocking()'s report of a call that held a
// PHP thread: which function of which extension, in which of libc's calls.
//
//export goNonblockBlocked
func goNonblockBlocked(ext, fn, call *C.char, ms C.long) {
	function := C.GoString(fn)
	if !blockedLogged.due(function, time.Now()) {
		return
	}
	core.Logger().Warn("a blocking call held the PHP thread",
		"function", function, "extension", C.GoString(ext), "call", C.GoString(call), "ms", int64(ms),
		"hint", "list the extension with $app->nonBlocking() to have its waits suspend only the fiber")
}
