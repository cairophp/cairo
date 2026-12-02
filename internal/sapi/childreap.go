package sapi

import "C"

import (
	"errors"
	"os"
	"syscall"

	"golang.org/x/sys/unix"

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
// lives as long as the child. It waits through the pidfd, which is this
// child's and no other's: by its pid, it could reap a child that took the
// same number once another wait (waitpid(-1) of the script) reaped this one.
func reapChild(pidfd, pid int) {
	reaped := func() bool {
		for {
			var info unix.Siginfo
			err := unix.Waitid(unix.P_PIDFD, pidfd, &info, unix.WEXITED|unix.WNOHANG, nil)
			if !errors.Is(err, unix.EINTR) {
				// Linux fills info only for a child it reaped. ECHILD: somebody
				// else has.
				return info.Signo == int32(unix.SIGCHLD) || errors.Is(err, unix.ECHILD)
			}
		}
	}
	err := unix.SetNonblock(pidfd, true)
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
