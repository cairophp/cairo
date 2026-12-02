package sapi

import (
	"os/exec"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// started runs a child that ends at once, with a pidfd when asked.
func started(t *testing.T, withPidfd bool) (pid, pidfd int) {
	t.Helper()
	cmd := exec.Command("true")
	pidfd = -1
	if withPidfd {
		cmd.SysProcAttr = &syscall.SysProcAttr{PidFD: &pidfd}
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid, pidfd
}

// waitable reports whether pid is a child that has ended and that nobody
// reaped, without reaping it.
func waitable(t *testing.T, pid int) bool {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		var info unix.Siginfo
		err := unix.Waitid(unix.P_PID, pid, &info, unix.WEXITED|unix.WNOHANG|unix.WNOWAIT, nil)
		if err != nil {
			return false // ECHILD: no such child
		}
		if info.Signo != 0 {
			return true
		}
	}
	return false
}

// A child given up at a deadline is reaped through its pidfd, and no other
// child is.
func TestReapChildTakesItsOwnChild(t *testing.T) {
	pid, pidfd := started(t, true)
	other, _ := started(t, false)
	if !waitable(t, other) {
		t.Fatal("the other child did not end")
	}
	reapChild(pidfd, pid)
	if waitable(t, pid) {
		t.Error("the child is still there to be waited for")
	}
	if !waitable(t, other) {
		t.Error("another child was reaped")
	}
	_, _ = syscall.Wait4(other, nil, 0, nil)
}

// A child that something else reaped first (the script's waitpid(-1))
// leaves its number free: the child that has that number now is not the
// one to reap.
func TestReapChildLeavesAChildThatTookItsNumber(t *testing.T) {
	pid, pidfd := started(t, true)
	if _, err := syscall.Wait4(pid, nil, 0, nil); err != nil {
		t.Fatal(err)
	}
	other, _ := started(t, false)
	if !waitable(t, other) {
		t.Fatal("the other child did not end")
	}
	reapChild(pidfd, other) // as if other had taken pid's number
	if !waitable(t, other) {
		t.Error("a child that was not the given-up one was reaped")
	}
	_, _ = syscall.Wait4(other, nil, 0, nil)
}
