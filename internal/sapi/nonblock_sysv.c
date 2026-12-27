// System V semaphores and message queues (sysvsem, sysvmsg), defined by
// the binary as nonblock_calls.c has the calls on descriptors.
//
// The kernel has nothing to wait on for a semaphore or a queue but the
// call itself, and what the call takes cannot be handed from one thread to
// another once a fiber no longer waits for it (a message that was received
// is gone from the queue). So a listed call asks without waiting, and its
// fiber asks again until the call can be made: at once, then after 1 ms,
// 2, 4, 8, and every 16 ms from then on, as for a record lock.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <sys/ipc.h>
#include <sys/msg.h>
#include <sys/sem.h>
#include <sys/syscall.h>
#include <unistd.h>

#include <php.h>

#include "nonblock.h"
#include "own.h"

#define real_semop(id, ops, n) ((int)syscall(SYS_semop, id, ops, n))
#define real_msgrcv(id, msg, size, type, flags) ((ssize_t)syscall(SYS_msgrcv, id, msg, size, type, flags))
#define real_msgsnd(id, msg, size, flags) ((int)syscall(SYS_msgsnd, id, msg, size, flags))

// A call that has no time to count down, made again where a signal of Go's
// ended it (nb_again()).
#define NB_OUT(call) __extension__({ \
	long nb_out_; \
	sig_atomic_t nb_signals_; \
	do { \
		nb_signals_ = nb_script_signals; \
		nb_out_ = (call); \
	} while (nb_out_ < 0 && nb_again(nb_signals_)); \
	nb_out_; })

enum { ASK_AGAIN, ASK_WAITING, ASK_ENDED };

// Parks the fiber before it asks again. Waiting: it cannot be parked, and
// the caller makes the call that waits. Ended: its context did, an
// exception is thrown and errno says ECANCELED.
static int ask_again(int *ms)
{
	int w = nb_park(NULL, 0, *ms, NB_RAW);
	if (*ms < 16) {
		*ms *= 2;
	}
	if (w == NB_ENDED) {
		errno = ECANCELED;
		return ASK_ENDED;
	}
	return w == NB_DECLINED ? ASK_WAITING : ASK_AGAIN;
}

#define SEM_OPS 8   // sysvsem asks for three at most

int semop(int id, struct sembuf *ops, size_t n)
{
	struct sembuf asking[SEM_OPS];
	bool waits = n > 0 && n <= SEM_OPS;
	for (size_t i = 0; waits && i < n; i++) {
		asking[i] = ops[i];
		asking[i].sem_flg |= IPC_NOWAIT;
		waits = !(ops[i].sem_flg & IPC_NOWAIT);
	}
	if (!waits || nb_listed() == 0) {
		return NB_WATCHED("semop", (int)NB_OUT(real_semop(id, ops, n)));
	}
	for (int ms = 1;;) {
		int r = real_semop(id, asking, n);
		if (r == 0 || errno != EAGAIN) {
			return r;
		}
		int again = ask_again(&ms);
		if (again != ASK_AGAIN) {
			return again == ASK_ENDED ? -1 : real_semop(id, ops, n);
		}
	}
}

ssize_t msgrcv(int id, void *msg, size_t size, long type, int flags)
{
	if ((flags & IPC_NOWAIT) || nb_listed() == 0) {
		return NB_WATCHED("msgrcv", (ssize_t)NB_OUT(real_msgrcv(id, msg, size, type, flags)));
	}
	for (int ms = 1;;) {
		ssize_t r = real_msgrcv(id, msg, size, type, flags | IPC_NOWAIT);
		if (r >= 0 || errno != ENOMSG) {
			return r;
		}
		int again = ask_again(&ms);
		if (again != ASK_AGAIN) {
			return again == ASK_ENDED ? -1 : real_msgrcv(id, msg, size, type, flags);
		}
	}
}

int msgsnd(int id, const void *msg, size_t size, int flags)
{
	if ((flags & IPC_NOWAIT) || nb_listed() == 0) {
		return NB_WATCHED("msgsnd", (int)NB_OUT(real_msgsnd(id, msg, size, flags)));
	}
	for (int ms = 1;;) {
		int r = real_msgsnd(id, msg, size, flags | IPC_NOWAIT);
		if (r == 0 || errno != EAGAIN) {
			return r;
		}
		int again = ask_again(&ms);
		if (again != ASK_AGAIN) {
			return again == ASK_ENDED ? -1 : real_msgsnd(id, msg, size, flags);
		}
	}
}
