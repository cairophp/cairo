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
// (nonblock_calls.c). This side's end is close-on-exec, so no other child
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

extern char **environ;

// The children of popen(), each with its stream. One whose fiber waits no
// more (its context ended) has no stream, and is waited for when the next
// one starts.
typedef struct piped {
	struct piped *next;
	FILE *file;
	pid_t pid;
} piped;

static piped *children;
static pthread_mutex_t children_lock = PTHREAD_MUTEX_INITIALIZER;

static void keep(piped *child)
{
	pthread_mutex_lock(&children_lock);
	child->next = children;
	children = child;
	pthread_mutex_unlock(&children_lock);
}

// Takes the child of file off the list, and with no file the children
// without a stream that have ended. Returns the one of file.
static piped *take(FILE *file)
{
	piped *found = NULL;
	pthread_mutex_lock(&children_lock);
	for (piped **at = &children; *at != NULL;) {
		piped *child = *at;
		if (file != NULL && child->file == file && found == NULL) {
			found = child;
			*at = child->next;
		} else if (file == NULL && child->file == NULL && waitpid(child->pid, NULL, WNOHANG) != 0) {
			*at = child->next;
			free(child);
		} else {
			at = &child->next;
		}
	}
	pthread_mutex_unlock(&children_lock);
	return found;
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
#ifdef __GLIBC__
		char *argv[] = {"sh", "-c", "--", (char *)command, NULL};
#else
		char *argv[] = {"sh", "-c", (char *)command, NULL};
#endif
		err = posix_spawn(pid, "/bin/sh", &actions, NULL, argv, environ);
	}
	posix_spawn_file_actions_destroy(&actions);
	return err;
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
	take(NULL);
	piped *child = malloc(sizeof(*child));
	FILE *file = child != NULL ? fdopen(ends[mine], mine == 0 ? "r" : "w") : NULL;
	int err = file != NULL ? shell(command, ends[1 - mine], 1 - mine, &child->pid) : errno;
	close(ends[1 - mine]);
	if (err != 0) {
		if (file != NULL) {
			fclose(file);
		} else {
			close(ends[mine]);
		}
		free(child);
		errno = err;
		return NULL;
	}
	child->file = file;
	keep(child);
	return file;
}

int pclose(FILE *file)
{
	piped *child = take(file);
	fclose(file);
	if (child == NULL) {
		errno = ECHILD;   // not a stream of popen()
		return -1;
	}
	int status = 0;
	pid_t ended;
	while ((ended = waitpid(child->pid, &status, 0)) < 0 && errno == EINTR) {
	}
	int err = ended < 0 ? errno : 0;
	if (err == ECANCELED) {
		// The fiber's context ended. The child goes on, and is waited for later.
		child->file = NULL;
		keep(child);
	} else {
		free(child);
	}
	if (ended < 0) {
		errno = err;
		return -1;
	}
	return status;
}
