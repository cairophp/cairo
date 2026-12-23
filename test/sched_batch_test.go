package test

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

// The scheduling policies of <sched.h> as /proc names them.
const (
	policyNormal = 0
	policyBatch  = 3
	policyIdle   = 5
)

// startedAsEnv has the test binary start a command in its own place, under
// what a test cannot give a child otherwise, a list with commas between:
// "idle" and "batch" are scheduling policies, and "errno" and "kill" are a
// sandbox that refuses sched_setscheduler() with EPERM or by ending the
// process that calls it.
const startedAsEnv = "CAIRO_TEST_STARTED_AS"

// The helper's exit status when the kernel does not let it set the scene.
const noSceneStatus = 3

// ownPidNamespace starts a command in a pid namespace of its own, with the
// /proc of the one it was started from, as `unshare --pid --fork` does
// without --mount-proc. It is no scene of the helper's: a process gets a
// pid namespace as it is made.
const ownPidNamespace = "pidns"

func inOwnPidNamespace() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		Cloneflags:  syscall.CLONE_NEWUSER | syscall.CLONE_NEWPID,
		UidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getuid(), Size: 1}},
		GidMappings: []syscall.SysProcIDMap{{ContainerID: 0, HostID: os.Getgid(), Size: 1}},
	}
}

func init() {
	how := os.Getenv(startedAsEnv)
	if how == "" {
		return
	}
	// The filter and the policy are a thread's, and exec keeps those of
	// the thread that calls it.
	runtime.LockOSThread()
	err := setScene(how)
	if err == nil {
		_ = os.Unsetenv(startedAsEnv)
		err = syscall.Exec(os.Args[1], os.Args[1:], os.Environ())
	}
	fmt.Fprintln(os.Stderr, "started as", how+":", err)
	os.Exit(noSceneStatus)
}

func setScene(how string) error {
	for _, scene := range strings.Split(how, ",") {
		var err error
		switch scene {
		case "idle":
			err = startPolicy(policyIdle)
		case "batch":
			err = startPolicy(policyBatch)
		case "errno":
			err = refuseSchedSetscheduler(unix.SECCOMP_RET_ERRNO | uint32(unix.EPERM))
		case "kill":
			err = refuseSchedSetscheduler(unix.SECCOMP_RET_KILL_PROCESS)
		default:
			err = fmt.Errorf("no such scene")
		}
		if err != nil {
			return fmt.Errorf("%s: %w", scene, err)
		}
	}
	return nil
}

// startPolicy gives the calling thread a scheduling policy that has no
// priority.
func startPolicy(policy uintptr) error {
	var priority int32 // sched_param
	_, _, errno := syscall.Syscall(syscall.SYS_SCHED_SETSCHEDULER, 0, policy, uintptr(unsafe.Pointer(&priority)))
	if errno != 0 {
		return errno
	}
	return nil
}

// refuseSchedSetscheduler installs a seccomp filter on the calling thread
// that answers sched_setscheduler() with action and allows every other
// system call.
func refuseSchedSetscheduler(action uint32) error {
	filter := []unix.SockFilter{
		{Code: unix.BPF_LD | unix.BPF_W | unix.BPF_ABS, K: 0}, // seccomp_data.nr, the call's number
		{Code: unix.BPF_JMP | unix.BPF_JEQ | unix.BPF_K, K: unix.SYS_SCHED_SETSCHEDULER, Jt: 0, Jf: 1},
		{Code: unix.BPF_RET | unix.BPF_K, K: action},
		{Code: unix.BPF_RET | unix.BPF_K, K: unix.SECCOMP_RET_ALLOW},
	}
	prog := unix.SockFprog{Len: uint16(len(filter)), Filter: &filter[0]}
	if err := unix.Prctl(unix.PR_SET_NO_NEW_PRIVS, 1, 0, 0, 0); err != nil {
		return err
	}
	return unix.Prctl(unix.PR_SET_SECCOMP, unix.SECCOMP_MODE_FILTER, uintptr(unsafe.Pointer(&prog)), 0, 0)
}

// canStartAs reports whether this kernel lets the helper set the scene how:
// it starts a command that does nothing.
func canStartAs(t *testing.T, how string) bool {
	t.Helper()
	nothing, err := exec.LookPath("true")
	if err != nil {
		return false
	}
	if how == ownPidNamespace {
		cmd := exec.Command(nothing)
		cmd.SysProcAttr = inOwnPidNamespace()
		return cmd.Run() == nil
	}
	cmd := exec.Command(os.Args[0], nothing)
	cmd.Args = []string{os.Args[0], nothing}
	cmd.Env = append(os.Environ(), startedAsEnv+"="+how)
	return cmd.Run() == nil
}

// lockedBuffer is a server's output, which the test reads while the server
// writes.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// servePolicies serves examples/timeslice, started as how names ("" for a
// plain start), and returns how many of the server's threads have each
// scheduling policy once it has answered some requests, with its output.
func servePolicies(t *testing.T, how string, env []string, args ...string) (map[int]int, string) {
	t.Helper()
	addr := freeAddr()
	serve := append([]string{"serve", "../examples/timeslice/server.php", "--threads", "1"}, args...)
	cmd := exec.Command(cairoBin, serve...)
	switch how {
	case "":
	case ownPidNamespace:
		cmd.SysProcAttr = inOwnPidNamespace()
	default:
		cmd = exec.Command(os.Args[0], append([]string{cairoBin}, serve...)...)
		env = append(env, startedAsEnv+"="+how)
	}
	cmd.Env = append(append(os.Environ(), env...), "CAIRO_HTTP="+addr)
	log := &lockedBuffer{}
	cmd.Stdout, cmd.Stderr = log, log
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Signal(os.Interrupt)
		_ = cmd.Wait()
	})
	if err := waitFor(addr, 10*time.Second); err != nil {
		t.Fatalf("%v\n%s", err, log.String())
	}
	// Requests side by side, so that Go has started the threads it serves
	// with: a new thread has the policy of the one that made it.
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Get("http://" + addr + "/quick")
			if err != nil {
				t.Error(err)
				return
			}
			resp.Body.Close()
		}()
	}
	wg.Wait()
	return threadPolicies(t, cmd.Process.Pid), log.String()
}

// threadPolicies counts the threads of the process pid by their scheduling
// policy, which is field 41 of a thread's stat.
func threadPolicies(t *testing.T, pid int) map[int]int {
	t.Helper()
	tasks, err := filepath.Glob(fmt.Sprintf("/proc/%d/task/*/stat", pid))
	if err != nil || len(tasks) == 0 {
		t.Fatalf("no threads of %d: %v", pid, err)
	}
	policies := map[int]int{}
	for _, task := range tasks {
		stat, err := os.ReadFile(task)
		if err != nil {
			continue // the thread ended meanwhile
		}
		// The name, field 2, is in brackets and may hold spaces: the
		// fields after it are counted from the last bracket.
		fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
		if len(fields) < 39 {
			t.Fatalf("%s: %q", task, stat)
		}
		policy, err := strconv.Atoi(fields[38])
		if err != nil {
			t.Fatalf("%s: %v", task, err)
		}
		policies[policy]++
	}
	return policies
}

const policyKept = "keep the normal scheduling policy"

// The server's threads have Linux's batch policy, so that a thread of Go's
// that wakes does not take the CPU from PHP. The watcher of the time slices
// is the one thread that keeps the normal policy, and takes it also where
// whoever started the server gave the process the batch policy.
func TestServerThreadsHaveTheBatchPolicy(t *testing.T) {
	for _, how := range []string{"", "batch"} {
		name := "started as usual"
		if how != "" {
			name = "started as " + how
		}
		t.Run(name, func(t *testing.T) {
			if how != "" && !canStartAs(t, how) {
				t.Skipf("a process cannot be started as %q here", how)
			}
			policies, log := servePolicies(t, how, nil)
			if strings.Contains(log, policyKept) {
				t.Skipf("the policy is refused here:\n%s", log)
			}
			if policies[policyNormal] != 1 || policies[policyBatch] < 4 || len(policies) != 2 {
				t.Fatalf("policies of the threads (policy: threads) = %v, want every thread batch (%d) but the watcher (%d)\n%s",
					policies, policyBatch, policyNormal, log)
			}
		})
	}
}

// The switch and its variable leave every thread as it was, and so does a
// policy that whoever started the server chose for it.
func TestBatchPolicyLeavesThreadsAlone(t *testing.T) {
	for _, c := range []struct {
		name, how string
		env, args []string
		want      int
	}{
		{name: "the flag", args: []string{"--sched-batch=false"}, want: policyNormal},
		{name: "the variable", env: []string{"CAIRO_SCHED_BATCH=off"}, want: policyNormal},
		{name: "another policy", how: "idle", want: policyIdle},
		{name: "the flag under the batch policy", how: "batch", args: []string{"--sched-batch=false"}, want: policyBatch},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.how != "" && !canStartAs(t, c.how) {
				t.Skipf("a process cannot be started as %q here", c.how)
			}
			policies, log := servePolicies(t, c.how, c.env, c.args...)
			if len(policies) != 1 || policies[c.want] == 0 {
				t.Fatalf("policies of the threads (policy: threads) = %v, want only %d\n%s", policies, c.want, log)
			}
			if strings.Contains(log, policyKept) {
				t.Fatalf("a warning for a policy that nobody asked for:\n%s", log)
			}
		})
	}
}

// A sandbox that refuses the policy does not keep the server from starting,
// whether it answers the call with an error or ends the process that makes
// it: the server says so and no thread of it asks again, the watcher of the
// time slices included, which would set its own where the process was
// started under the batch policy.
func TestBatchPolicyRefusedByTheSandbox(t *testing.T) {
	const ended = "the sandbox ends a process"
	for _, c := range []struct {
		how, why string
		want     int
	}{
		{how: "errno", why: "operation not permitted", want: policyNormal},
		{how: "kill", why: ended, want: policyNormal},
		{how: "batch,kill", why: ended, want: policyBatch},
	} {
		t.Run(c.how, func(t *testing.T) {
			if !canStartAs(t, c.how) {
				t.Skip("no seccomp filter can be installed here")
			}
			policies, log := servePolicies(t, c.how, nil)
			if len(policies) != 1 || policies[c.want] == 0 {
				t.Fatalf("policies of the threads (policy: threads) = %v, want only %d\n%s", policies, c.want, log)
			}
			if !strings.Contains(log, policyKept) || !strings.Contains(log, c.why) {
				t.Fatalf("the server does not say that its threads kept their policy because %q:\n%s", c.why, log)
			}
		})
	}
}

// A /proc that was mounted in another pid namespace than the server's lists
// the server's threads by numbers that are not theirs where the server
// asks, and such a number can be a thread of another process there: the
// server gives no thread the policy by one, and says that its own kept the
// normal policy.
func TestBatchPolicyUnderAnotherNamespacesProc(t *testing.T) {
	if !canStartAs(t, ownPidNamespace) {
		t.Skip("no pid namespace can be made here")
	}
	policies, log := servePolicies(t, ownPidNamespace, nil)
	if len(policies) != 1 || policies[policyNormal] == 0 {
		t.Fatalf("policies of the threads (policy: threads) = %v, want only %d\n%s", policies, policyNormal, log)
	}
	if !strings.Contains(log, policyKept) || !strings.Contains(log, "another pid namespace") {
		t.Fatalf("the server does not say that /proc did not list its threads:\n%s", log)
	}
}
