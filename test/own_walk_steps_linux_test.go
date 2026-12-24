package test

import (
	"errors"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

// A walk of own_walk.h runs no more instructions for an element than PHP's
// own loop does with the array held by hand. The count is exact: the program
// of testdata/walk-ext/steps.c is run one instruction at a time between its
// marks, over 16 elements and over 48, and the difference is what 32 more
// elements cost, whatever the compiler made of the loop and wherever it put
// it. Four walks failed here before this one: one that asked the table where
// its elements are at every step (14 to 21 instructions for an element, where
// PHP's loop has 5 or 6), one that looked for the next element in a loop of
// its own (one more), one that counted the keys of a list down from the
// count (up to three more with Clang), and one whose hint that a place is in
// use sat in a function, where Clang loses it (one more for two elements).
// Time tells none of the last three apart on a machine that puts a loop
// where it likes (the same loop measured 20% apart by its place). A compiler
// that needs more for the walk than for PHP's loop fails here too: read both
// loops (cc -O2 -S), measure walk_t_total against walk_t_total_hand, and say
// here what it is.
func TestAWalkRunsNoMoreThanPHPsLoop(t *testing.T) {
	_, includes := phpIncludes(t)
	for _, compiler := range []string{"gcc", "clang"} {
		t.Run(compiler, func(t *testing.T) {
			cc, err := exec.LookPath(compiler)
			if err != nil {
				t.Skipf("no %s", compiler)
			}
			program := filepath.Join(t.TempDir(), "steps")
			args := append([]string{"-O2", "-o", program, "testdata/walk-ext/steps.c"}, includes...)
			if out, err := exec.Command(cc, args...).CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, out)
			}
			for _, kind := range []string{"list", "map"} {
				few := stepsBetweenMarks(t, 4, program, kind, "16")
				many := stepsBetweenMarks(t, 4, program, kind, "48")
				for i, walk := range []string{"of the values", "with the keys"} {
					byHand, onTheLayer := many[2*i]-few[2*i], many[2*i+1]-few[2*i+1]
					t.Logf("a walk %s of a %s, 32 elements more: %d instructions on the layer, %d in PHP's loop",
						walk, kind, onTheLayer, byHand)
					if onTheLayer > byHand {
						t.Errorf("a walk %s of a %s runs %d instructions for 32 elements more, and PHP's own loop %d",
							walk, kind, onTheLayer, byHand)
					}
				}
			}
		})
	}
}

// stepsBetweenMarks runs a program that raises SIGUSR1 at each of its marks,
// one instruction at a time from the first mark on, and returns how many
// instructions ran before each of the marks that follow. The program has to
// end with status 0.
func stepsBetweenMarks(t *testing.T, marks int, program string, args ...string) []int {
	t.Helper()
	// Only the thread that started a process may trace it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	cmd := exec.Command(program, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Ptrace: true}
	if err := cmd.Start(); errors.Is(err, syscall.EPERM) {
		t.Skipf("no process may be traced here: %v", err)
	} else if err != nil {
		t.Fatal(err)
	}
	pid, ended := cmd.Process.Pid, false
	defer func() {
		if !ended {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	}()
	// The signal that stopped the program, or its end.
	var status syscall.WaitStatus
	stopped := func() syscall.Signal {
		if _, err := syscall.Wait4(pid, &status, 0, nil); err != nil {
			t.Fatal(err)
		}
		if ended = !status.Stopped(); ended {
			return -1
		}
		return status.StopSignal()
	}
	on := func(err error, want syscall.Signal) {
		if err != nil {
			t.Fatal(err)
		}
		if got := stopped(); got != want {
			t.Fatalf("the program stopped with %v (%#x), not with %v", got, uint32(status), want)
		}
	}
	// It starts stopped, and runs freely to its first mark.
	on(nil, syscall.SIGTRAP)
	on(syscall.PtraceCont(pid, 0), syscall.SIGUSR1)

	const most = 1 << 20
	steps := make([]int, 0, marks)
	for n := 0; len(steps) < marks; {
		if err := syscall.PtraceSingleStep(pid); err != nil {
			t.Fatal(err)
		}
		switch signal := stopped(); {
		case signal == syscall.SIGTRAP && n < most:
			n++
		case signal == syscall.SIGUSR1:
			steps, n = append(steps, n), 0
		default:
			t.Fatalf("the program stopped with %v (%#x) after %d instructions and %d marks", signal, uint32(status), n, len(steps))
		}
	}
	if err := syscall.PtraceCont(pid, 0); err != nil {
		t.Fatal(err)
	}
	if stopped(); !status.Exited() || status.ExitStatus() != 0 {
		t.Fatalf("%s %v ended with %#x: a walk on the layer found something else than PHP's loop", program, args, uint32(status))
	}
	return steps
}
