package test

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// stuckServer says what became of a server that did not listen on addr in
// time: the child of this test process that has addr in its command line or
// its environment. One that is alive has its threads listed (name, state and
// the system call each is in, from /proc) and is sent SIGQUIT, so that Go's
// runtime prints every goroutine's stack on the server's own output (the
// goroutine inside a cgo call names its C function); one that is not alive
// ended before it listened. Linux only, and bounded.
func stuckServer(addr string) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	pid := childWith(addr)
	if pid == 0 {
		return "\nno child of the test with that address is alive: the server ended before it listened"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nthe server (pid %d) is alive and has not listened:\n", pid)
	if status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid)); err == nil {
		for _, line := range strings.SplitN(string(status), "\n", 10)[:9] {
			fmt.Fprintf(&b, "  %s\n", line)
		}
	}
	tasks, _ := os.ReadDir(fmt.Sprintf("/proc/%d/task", pid))
	for i, task := range tasks {
		if i == 64 {
			fmt.Fprintf(&b, "  and %d threads more\n", len(tasks)-i)
			break
		}
		dir := fmt.Sprintf("/proc/%d/task/%s/", pid, task.Name())
		fmt.Fprintf(&b, "  thread %s %q state %s syscall %s\n", task.Name(), field(dir+"comm"), state(dir+"stat"), field(dir+"syscall"))
	}
	if err := syscall.Kill(pid, syscall.SIGQUIT); err == nil {
		b.WriteString("  sent SIGQUIT: its goroutines' stacks follow on its output\n")
		time.Sleep(time.Second)
	}
	if s := b.String(); len(s) > 16<<10 {
		return s[:16<<10] + "\n  (cut)"
	}
	return b.String()
}

// childWith is the pid of the child of this process whose command line or
// environment holds addr, or 0.
func childWith(addr string) int {
	me := strconv.Itoa(os.Getpid())
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, stat := range stats {
		dir := filepath.Dir(stat)
		if parent := strings.Fields(afterName(field(stat))); len(parent) < 2 || parent[1] != me {
			continue
		}
		cmdline, _ := os.ReadFile(dir + "/cmdline")
		environ, _ := os.ReadFile(dir + "/environ")
		if strings.Contains(string(cmdline), addr) || strings.Contains(string(environ), addr) {
			pid, _ := strconv.Atoi(filepath.Base(dir))
			return pid
		}
	}
	return 0
}

// field is the file's text on one line.
func field(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "(" + err.Error() + ")"
	}
	return strings.TrimSpace(strings.ReplaceAll(string(b), "\x00", " "))
}

// state is a thread's state letter, from its stat.
func state(path string) string {
	if f := strings.Fields(afterName(field(path))); len(f) > 0 {
		return f[0]
	}
	return "?"
}

// afterName is a stat line after its "(name)", which may hold spaces.
func afterName(stat string) string {
	if i := strings.LastIndexByte(stat, ')'); i >= 0 {
		return stat[i+1:]
	}
	return stat
}
