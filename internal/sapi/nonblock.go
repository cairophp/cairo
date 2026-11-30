package sapi

/*
#include "nonblock.h"
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"syscall"
	"time"

	"github.com/cairophp/cairo/internal/core"
)

// The waits of any listed extension suspend only its fiber (nonblock.c);
// the list is nonblocking.php's and App::nonBlocking()'s.
func init() {
	registerC(&C.cairo_nonblock)
	registerPHP("nonblocking.php")
	core.RegisterFiberOp("filewait", opFileWait)
}

// The calls a fiber leaves to Go, by their numbers in nonblock.h.
const (
	fileFlock     = 1
	fileFsync     = 2
	fileFdatasync = 3
	fileLibc      = 4
)

// opFileWait makes a call that has no descriptor to wait on, for a fiber
// that is parked meanwhile: a file lock that is held, a sync, a call that
// waits inside libc (fd is then the id it was registered under). The result
// is the call's errno, 0 when it succeeded.
func opFileWait(ctx context.Context, payload []byte) (any, string) {
	var req struct {
		Call int `json:"call"`
		Fd   int `json:"fd"`
		Arg  int `json:"arg"`
	}
	if err := json.Unmarshal(payload, &req); err != nil {
		return nil, err.Error()
	}
	var err error
	switch req.Call {
	case fileFlock:
		if err = flockUnder(ctx, req.Fd, req.Arg); err != nil && ctx.Err() != nil {
			return nil, core.CtxError(ctx)
		}
	case fileFsync:
		err = untilDone(func() error { return syscall.Fsync(req.Fd) })
	case fileFdatasync:
		err = untilDone(func() error { return syscall.Fdatasync(req.Fd) })
	case fileLibc:
		if err = libcCall(ctx, req.Fd); err != nil && ctx.Err() != nil {
			return nil, core.CtxError(ctx)
		}
	default:
		return nil, "filewait: unknown call"
	}
	var errno syscall.Errno
	switch {
	case err == nil:
		return 0, ""
	case errors.As(err, &errno):
		return int(errno), ""
	default:
		return int(syscall.EIO), ""
	}
}

// flockUnder is flock(fd, how), given up when ctx ends: the kernel has no
// way to end the wait for a lock, so it goes on alone, and a lock that
// comes for nobody is given back. It waits on a duplicate of fd, which
// shares fd's lock and stays this call's own whatever PHP does with fd.
func flockUnder(ctx context.Context, fd, how int) error {
	dup, _, errno := syscall.Syscall(syscall.SYS_FCNTL, uintptr(fd), syscall.F_DUPFD_CLOEXEC, 0)
	if errno != 0 {
		return errno
	}
	locked := make(chan error, 1)
	go func() {
		locked <- untilDone(func() error { return syscall.Flock(int(dup), how) })
	}()
	select {
	case err := <-locked:
		_ = syscall.Close(int(dup))
		return err
	case <-ctx.Done():
		go func() {
			if <-locked == nil {
				_ = syscall.Flock(int(dup), syscall.LOCK_UN)
			}
			_ = syscall.Close(int(dup))
		}()
		return ctx.Err()
	}
}

// untilDone makes call again while a signal interrupts it.
func untilDone(call func() error) error {
	for {
		if err := call(); !errors.Is(err, syscall.EINTR) {
			return err
		}
	}
}

var blockedLogged, sharedLogged logOnce

// goNonblockShared reports a listed call that waits on a descriptor another
// fiber of its thread already waits on: a connection that fibers share at a
// level where the extension's calls overlap.
//
//export goNonblockShared
func goNonblockShared(ext, fn *C.char) {
	function := C.GoString(fn)
	if !sharedLogged.due(function, time.Now()) {
		return
	}
	core.Logger().Warn("two fibers of a PHP thread wait on one connection",
		"function", function, "extension", C.GoString(ext),
		"hint", "give each fiber a connection of its own, or list the extension without concurrent: true so that its calls take turns")
}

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
