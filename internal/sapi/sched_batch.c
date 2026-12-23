#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include "sched_batch.h"

#include <errno.h>
#include <sched.h>
#include <signal.h>
#include <stdatomic.h>
#include <sys/prctl.h>
#include <sys/syscall.h>
#include <sys/wait.h>
#include <unistd.h>

// The kernel hands this flag back beside the policy, and only a privileged
// thread may take it off, so it is passed on as it came.
#ifndef SCHED_RESET_ON_FORK
#define SCHED_RESET_ON_FORK 0x40000000
#endif

// The system calls themselves: musl's sched_setscheduler() and
// sched_getscheduler() answer ENOSYS, because Linux means a thread where
// POSIX means a process. A thread is what is meant here.
static int policy_of(pid_t tid)
{
	return (int)syscall(SYS_sched_getscheduler, tid);
}

static int set_policy(pid_t tid, int policy)
{
	struct sched_param none = {0}; // the priority, which only a real-time policy has
	return (int)syscall(SYS_sched_setscheduler, tid, policy, &none);
}

// Whether the probe found that this process may give a thread a policy.
// Nothing here sets one before it has.
static atomic_int allowed;

// A thread's number as /proc lists it is a number of the pid namespace that
// the /proc was mounted in, which is not the process's own where it got a
// namespace afterwards (unshare --pid without a new /proc, a chroot into
// another tree): there the number is nobody's here, or a thread of another
// process. tgkill() with no signal answers for a thread of this process
// alone, in the namespace that the calls below mean.
static int own_thread(pid_t tid)
{
	return syscall(SYS_tgkill, getpid(), tid, 0) == 0;
}

// Only the normal policy is replaced: a thread with another one has it
// from whoever started the server (chrt, a service's CPUSchedulingPolicy).
int cairo_sched_batch_thread(int tid)
{
	if (!atomic_load(&allowed) || !own_thread(tid)) {
		return 0;
	}
	int policy = policy_of(tid);
	if (policy < 0) {
		return errno == ESRCH ? 0 : -errno;
	}
	if ((policy & ~SCHED_RESET_ON_FORK) != SCHED_OTHER) {
		return 0;
	}
	if (set_policy(tid, SCHED_BATCH | (policy & SCHED_RESET_ON_FORK)) != 0) {
		return errno == ESRCH ? 0 : -errno;
	}
	return 1;
}

// Whether the calling thread still has the normal policy after every listed
// thread was given the batch one: its own number was not among them.
int cairo_sched_batch_missed(void)
{
	if (!atomic_load(&allowed)) {
		return 0;
	}
	int policy = policy_of(0);
	return policy >= 0 && (policy & ~SCHED_RESET_ON_FORK) == SCHED_OTHER;
}

// The child's exit status when its policy is one that nobody would change.
#define NOT_ASKED 255

// A sandbox can answer a system call it does not allow by ending the
// process that makes it (a seccomp filter whose action is to kill, as a
// systemd unit's SystemCallFilter is without SystemCallErrorNumber). So the
// two calls are made by a child first, which is all that such an answer
// ends. The child makes system calls and nothing else: it is a copy of one
// thread of a process that has others. It asks for the batch policy also
// when it has it already, from whoever started the server: the watcher of
// the time slices sets its own policy then, and must know that it may.
static int ask_as_child(void)
{
	prctl(PR_SET_DUMPABLE, 0); // no core file of the server's memory for a signal that is an answer
	signal(SIGSYS, SIG_DFL);   // and none of Go's handlers for it
	int policy = policy_of(0);
	if (policy < 0) {
		return errno;
	}
	int kind = policy & ~SCHED_RESET_ON_FORK;
	if (kind != SCHED_OTHER && kind != SCHED_BATCH) {
		return NOT_ASKED;
	}
	return set_policy(0, SCHED_BATCH | (policy & SCHED_RESET_ON_FORK)) != 0 ? errno : 0;
}

int cairo_sched_batch_probe(void)
{
	pid_t child = fork();
	if (child < 0) {
		return errno;
	}
	if (child == 0) {
		_exit(ask_as_child());
	}
	int status;
	while (waitpid(child, &status, 0) < 0) {
		if (errno != EINTR) {
			return errno;
		}
	}
	if (!WIFEXITED(status)) {
		return -1;
	}
	if (WEXITSTATUS(status) == NOT_ASKED) {
		return 0;
	}
	if (WEXITSTATUS(status) == 0) {
		atomic_store(&allowed, 1);
	}
	return WEXITSTATUS(status);
}

void cairo_sched_normal_self(void)
{
	if (!atomic_load(&allowed)) {
		return;
	}
	int policy = policy_of(0);
	if (policy >= 0 && (policy & ~SCHED_RESET_ON_FORK) == SCHED_BATCH) {
		set_policy(0, SCHED_OTHER | (policy & SCHED_RESET_ON_FORK));
	}
}
