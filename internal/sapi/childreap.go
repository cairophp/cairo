package sapi

import "C"

import (
	"errors"
	"os"
	"syscall"

	"github.com/cairophp/cairo/internal/core"
)

// goReapChild waits for child pid in place of a fiber that waits no more
// (wait4() in nonblock_calls.c): its context ended, PHP gave the child up,
// and a child that nobody waits for stays in the process table when it has
// ended. pidfd is the child's, readable once it has ended, and is closed
// here.
//
//export goReapChild
func goReapChild(pidfd, pid C.int) {
	go reapChild(int(pidfd), int(pid))
}

// reapChild waits on Go's poller, which holds no thread: the goroutine
// lives as long as the child.
func reapChild(pidfd, pid int) {
	reaped := func() bool {
		for {
			if got, err := syscall.Wait4(pid, nil, syscall.WNOHANG, nil); !errors.Is(err, syscall.EINTR) {
				return got != 0
			}
		}
	}
	err := syscall.SetNonblock(pidfd, true)
	f := os.NewFile(uintptr(pidfd), "pidfd")
	defer f.Close()
	if err == nil {
		var conn syscall.RawConn
		if conn, err = f.SyscallConn(); err == nil {
			err = conn.Read(func(uintptr) bool { return reaped() })
		}
	}
	if err != nil && !reaped() {
		core.Logger().Warn("a child process whose request ended is not waited for", "pid", pid, "err", err)
	}
}
