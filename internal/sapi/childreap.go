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
	go func() {
		if err := reapChild(int(pidfd)); err != nil {
			core.Logger().Warn("a child process whose request ended is not waited for", "pid", int(pid), "err", err)
		}
	}()
}

// reapChild waits on Go's poller, which holds no thread: the goroutine
// lives as long as the child. It waits through the pidfd, which is this
// child's and no other's: by its pid, it could reap a child that took the
// same number once another wait (waitpid(-1) of the script) reaped this one.
func reapChild(pidfd int) error {
	var failed error
	over := func() bool {
		var done bool
		done, failed = waitPidfd(pidfd)
		return done
	}
	err := unix.SetNonblock(pidfd, true)
	f := os.NewFile(uintptr(pidfd), "pidfd")
	defer f.Close()
	if err == nil {
		var conn syscall.RawConn
		if conn, err = f.SyscallConn(); err == nil {
			err = conn.Read(func(uintptr) bool { return over() })
		}
	}
	if err != nil && over() {
		err = nil // the poller could not wait, and the child had ended
	}
	if err == nil {
		err = failed
	}
	return err
}

// waitPidfd reaps the child of pidfd if it has ended. done: there is nothing
// left to wait for. The child is reaped, by this call or by somebody else
// (ECHILD), or the kernel refuses the wait (err), as Linux 5.3 does, which
// has pidfds and no wait for one: waiting on would never end.
func waitPidfd(pidfd int) (done bool, err error) {
	for {
		var info unix.Siginfo
		err := unix.Waitid(unix.P_PIDFD, pidfd, &info, unix.WEXITED|unix.WNOHANG, nil)
		switch {
		case errors.Is(err, unix.EINTR):
		case err == nil:
			// Linux fills info only for a child it reaped.
			return info.Signo == int32(unix.SIGCHLD), nil
		case errors.Is(err, unix.ECHILD):
			return true, nil
		default:
			return true, err
		}
	}
}
