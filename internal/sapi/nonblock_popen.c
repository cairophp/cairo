// popen() and pclose() of the binary's own.
//
// libc's pclose() waits for the child inside libc, and only libc knows which
// child: that wait cannot be a fiber's. Made on another thread instead, it
// runs beside the popen() of the next fiber, and both C libraries get that
// wrong. glibc takes the stream off its list of popen()'s before it closes
// the pipe, so a child started in between keeps the pipe open, and a program
// that reads its input to the end (sendmail) waits for that child. musl
// closes the pipe before it takes the stream off, so the next child is told
// to close a descriptor number that may be its own pipe's by then, does not
// start, and musl waits for it with its list locked.
//
// So the pair is made here, from what libc has for it: a pipe, the shell
// started with posix_spawn(), a stream on this side's end, and the child's
// pid kept by its stream. pclose() closes the stream and waits with
// waitpid(), which parks the fiber of a listed call on the child's pidfd
// (nonblock_calls.c), and leaves a child whose fiber waits no more to Go. This side's end is close-on-exec, so no other child
// holds it, whoever starts one: the list of streams that a new child has to
// close is not needed.

#ifndef _GNU_SOURCE
#define _GNU_SOURCE
#endif
#include <errno.h>
#include <fcntl.h>
#include <pthread.h>
#include <spawn.h>
#include <stdio.h>
#include <stdlib.h>
#include <sys/wait.h>
#include <unistd.h>

#include "own.h"

extern char **environ;

// The children of popen(), each with its stream: a list in libc's memory,
// which a child is in from its popen() to its pclose().
typedef struct piped piped;
LIBC_SLOT(piped, piped_slot);
struct piped {
	piped_slot next;
	FILE *file;
	pid_t pid;
};

static piped_slot children;
static pthread_mutex_t children_lock = PTHREAD_MUTEX_INITIALIZER;

// Takes the child of file off the list: its pid, or -1 for a stream that
// popen() did not make.
static pid_t taken(FILE *file)
{
	OWN_LIBC_ONE(piped, child);
	pid_t pid = -1;
	pthread_mutex_lock(&children_lock);
	for (piped_slot *at = &children; libc_in(*at) != NULL; at = &libc_in(*at)->next) {
		if (libc_in(*at)->file == file) {
			libc_take(child, *at);
			libc_move(*at, libc_at(child).next);
			pid = libc_at(child).pid;
			break;
		}
	}
	pthread_mutex_unlock(&children_lock);
	return pid;
}

// Starts the shell on command with the pipe's end as its descriptor to, as
// libc's popen() starts it.
static int shell(const char *command, int end, int to, pid_t *pid)
{
	posix_spawn_file_actions_t actions;
	int err = posix_spawn_file_actions_init(&actions);
	if (err != 0) {
		return err;
	}
	err = posix_spawn_file_actions_adddup2(&actions, end, to);
	if (err == 0) {
		// unsafe: posix_spawn() takes the arguments as `char *` and copies
		// them for the child: it writes none.
		char *words = unsafe_not_const(command);
#ifdef __GLIBC__
		char *argv[] = {"sh", "-c", "--", words, NULL};
#else
		char *argv[] = {"sh", "-c", words, NULL};
#endif
		err = posix_spawn(pid, "/bin/sh", &actions, NULL, argv, environ);
	}
	posix_spawn_file_actions_destroy(&actions);
	return err;
}

// Starts the shell on command with a stream on this side's end of the pipe,
// and keeps the child with its stream. Returns 0 with the stream, or the
// error, with both ends closed.
static int piped_to(const char *command, int mine, const int *ends, FILE **stream)
{
	OWN_LIBC_ONE(piped, child);
	FILE *file = libc_one(child) ? fdopen(ends[mine], mine == 0 ? "r" : "w") : NULL;
	int err = file != NULL ? shell(command, ends[1 - mine], 1 - mine, &libc_at(child).pid) : errno;
	close(ends[1 - mine]);
	if (err != 0) {
		if (file != NULL) {
			fclose(file);
		} else {
			close(ends[mine]);
		}
		return err;
	}
	libc_at(child).file = file;
	pthread_mutex_lock(&children_lock);
	libc_move(libc_at(child).next, children);
	libc_keep(children, child);
	pthread_mutex_unlock(&children_lock);
	*stream = file;
	return 0;
}

FILE *popen(const char *command, const char *mode)
{
	int mine = *mode == 'r' ? 0 : *mode == 'w' ? 1 : -1;   // the end that stays here
	int ends[2];
	if (mine < 0) {
		errno = EINVAL;
		return NULL;
	}
	if (pipe2(ends, O_CLOEXEC) != 0) {
		return NULL;
	}
	FILE *file = NULL;
	int err = piped_to(command, mine, ends, &file);
	if (err != 0) {
		errno = err;
		return NULL;
	}
	return file;
}

int pclose(FILE *file)
{
	pid_t pid = taken(file);
	fclose(file);
	if (pid < 0) {
		errno = ECHILD;   // not a stream of popen()
		return -1;
	}
	int status = 0;
	pid_t ended;
	while ((ended = waitpid(pid, &status, 0)) < 0 && errno == EINTR) {
	}
	// A fiber whose context ended waits no more (ECANCELED): the child
	// goes on, and waitpid() has left it to Go.
	return ended < 0 ? -1 : status;
}
