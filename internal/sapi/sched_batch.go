package sapi

/*
#include "sched_batch.h"
*/
import "C"

import (
	"errors"
	"os"
	"strconv"
	"syscall"
)

// Linux's batch policy (SCHED_BATCH) for the server's threads. A thread of
// the normal policy that wakes takes the CPU from the thread that runs
// there. Go's threads wake for a request that arrives and for an answer
// that leaves, about three times a request, and on a server whose CPUs all
// run PHP each of those wakes pushed a PHP thread off its CPU for a few
// microseconds of Go. A batch thread that wakes waits for a CPU that is
// free, or for the turn of the thread that runs to end (a few milliseconds
// at most), so Go takes what has arrived meanwhile in one turn. With a CPU
// free nothing changes: the thread runs there at once.
//
// The policy is a thread's, and a new thread has its maker's: every thread
// that the process has by now gets it, so every later one has it too, PHP's
// included. The watcher of the time slices takes the normal policy back
// (timeslice.c): its wake is the one that is meant to come while every CPU
// runs PHP. A process that the app starts inherits the policy as well.
//
// Only a thread of the normal policy is changed: another one is the choice
// of whoever started the server (chrt, a service's CPUSchedulingPolicy).
//
// What it costs is what Go does alone while every CPU runs PHP: a file it
// serves, a cached answer, taking a new request in. Those wait for a turn's
// end there, where they interrupted PHP before.

// SchedBatch gives the process's threads the batch policy, before the
// engine starts its own. It needs no privilege. Where the kernel or a
// sandbox refuses, it returns the reason and the server runs as it did: a
// child asks first, because a sandbox may end the process that asks.
func SchedBatch() error {
	switch refused := C.cairo_sched_batch_probe(); {
	case refused < 0:
		return errors.New("the sandbox ends a process that asks for a scheduling policy")
	case refused > 0:
		return syscall.Errno(refused)
	}
	// A thread that started during a pass, from one that was not changed
	// yet, is found by the next.
	for pass := 0; pass < 8; pass++ {
		changed, err := batchThreads()
		if err != nil {
			return err
		}
		if !changed {
			return listedOwn()
		}
	}
	return errors.New("the process kept starting threads")
}

// listedOwn says whether the threads that /proc listed were this process's.
// A /proc that was mounted in another pid namespace lists them by numbers
// that are not theirs here: none was changed then, and the thread that asks
// still has the normal policy.
func listedOwn() error {
	if C.cairo_sched_batch_missed() != 0 {
		return errors.New("/proc/self/task lists none of this process's threads: the /proc mounted here is another pid namespace's")
	}
	return nil
}

// batchThreads gives the policy to each thread of the process that has the
// normal one, and says whether there was one. A number that /proc lists is
// only asked about: C changes it when it is a thread of this process.
func batchThreads() (bool, error) {
	tasks, err := os.ReadDir("/proc/self/task")
	if err != nil {
		return false, err
	}
	changed := false
	for _, task := range tasks {
		tid, err := strconv.Atoi(task.Name())
		if err != nil {
			continue
		}
		switch did := C.cairo_sched_batch_thread(C.int(tid)); {
		case did < 0:
			return false, syscall.Errno(-did)
		case did > 0:
			changed = true
		}
	}
	return changed, nil
}
