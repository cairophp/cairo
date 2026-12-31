package test

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A server that ended before it listened is reported with how it ended, and
// can still be waited for.
func TestAServerThatEndedIsReportedWithHow(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("reads /proc")
	}
	for want, end := range map[string]string{
		"exit status 3,":    "exit(3);",
		"signal 9, killed,": "posix_kill(getmypid(), 9);",
	} {
		cmd := exec.Command(cairoBin, "php", "-r", end)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		stat := fmt.Sprintf("/proc/%d/stat", cmd.Process.Pid)
		for deadline := time.Now().Add(10 * time.Second); state(stat) != "Z" && time.Now().Before(deadline); {
			time.Sleep(10 * time.Millisecond)
		}
		if got := stuckServer("no server's address"); !strings.Contains(got, fmt.Sprintf("(pid %d) has ended (%s after ", cmd.Process.Pid, want)) {
			t.Errorf("a server that ended with %q is reported so: %s", end, got)
		}
		if err := cmd.Wait(); err == nil {
			t.Errorf("%q: the server's status is gone", end)
		}
	}
}

// stuckServer says what became of a server that did not listen on addr in
// time: the child of this test process that has addr in its command line,
// its environment or the cairo.yml of its working directory. One that is
// alive has its threads listed (name, state and the system call each is in,
// from /proc) and is sent SIGQUIT, so that Go's runtime prints every
// goroutine's stack on the server's own output (the goroutine inside a cgo
// call names its C function). Where there is none, a child of the binary's
// name that has ended and is not reaped yet is named with how it ended: one
// that crashes before Go has its signal handlers writes nothing itself.
// Linux only, and bounded.
func stuckServer(addr string) string {
	if runtime.GOOS != "linux" {
		return ""
	}
	pid := childWith(addr)
	if pid == 0 {
		if ended := endedChild(); ended != 0 {
			return fmt.Sprintf("\nno live child of the test has the address in its command line, its environment or its cairo.yml; a child named %s (pid %d) has ended (%s) and is not reaped yet", filepath.Base(cairoBin), ended, howItEnded(ended))
		}
		return "\nno live child of the test has the address in its command line, its environment or its cairo.yml"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "\nthe server (pid %d) is alive and has not listened:\n", pid)
	if status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid)); err == nil {
		lines := strings.SplitN(string(status), "\n", 10)
		for _, line := range lines[:min(len(lines), 9)] {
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

// childWith is the pid of the live child of this process whose command
// line, environment or working directory's cairo.yml holds addr, or 0.
func childWith(addr string) int {
	for _, dir := range children() {
		cmdline, _ := os.ReadFile(dir + "/cmdline")
		environ, _ := os.ReadFile(dir + "/environ")
		yml, _ := os.ReadFile(dir + "/cwd/cairo.yml")
		if state(dir+"/stat") != "Z" && (strings.Contains(string(cmdline), addr) || strings.Contains(string(environ), addr) || strings.Contains(string(yml), addr)) {
			pid, _ := strconv.Atoi(filepath.Base(dir))
			return pid
		}
	}
	return 0
}

// endedChild is the pid of a child of this process of the tests' binary's
// name that has ended and is not reaped yet (state Z), or 0.
func endedChild() int {
	name := filepath.Base(cairoBin)
	for _, dir := range children() {
		if comm := field(dir + "/comm"); state(dir+"/stat") == "Z" && comm != "" && strings.HasPrefix(name, comm) {
			pid, _ := strconv.Atoi(filepath.Base(dir))
			return pid
		}
	}
	return 0
}

// howItEnded is the exit status of an ended child that is not reaped yet, or
// the signal that ended it, and the CPU time it had, which tells how far it
// came. It is read from the child's stat (proc_pid_stat(5): utime, stime and
// exit_code are the fields 14, 15 and 52, and afterName begins at the third),
// so that whoever started the child can still wait for it.
func howItEnded(pid int) string {
	f := strings.Fields(afterName(field(fmt.Sprintf("/proc/%d/stat", pid))))
	if len(f) < 50 {
		return "its status is not known"
	}
	user, _ := strconv.Atoi(f[11])
	system, _ := strconv.Atoi(f[12])
	code, err := strconv.Atoi(f[49])
	if err != nil {
		return "its status is not known"
	}
	how := fmt.Sprintf("exit status %d", syscall.WaitStatus(code).ExitStatus())
	if status := syscall.WaitStatus(code); status.Signaled() {
		how = fmt.Sprintf("signal %d, %v", int(status.Signal()), status.Signal())
	}
	return fmt.Sprintf("%s, after %d ms of CPU time", how, (user+system)*10) // a tick is 10 ms
}

// children are the /proc directories of this process's children.
func children() []string {
	me := strconv.Itoa(os.Getpid())
	var dirs []string
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, stat := range stats {
		if parent := strings.Fields(afterName(field(stat))); len(parent) >= 2 && parent[1] == me {
			dirs = append(dirs, filepath.Dir(stat))
		}
	}
	return dirs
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
