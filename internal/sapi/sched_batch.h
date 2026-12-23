#ifndef CAIRO_SCHED_BATCH_H
#define CAIRO_SCHED_BATCH_H

// Linux's batch policy for the server's threads (sched_batch.go).

// Whether a thread may ask for a policy here: 0 when it may (or has a policy
// that nothing here would change), the errno of the kernel's refusal, or -1
// when the sandbox ends whoever asks. It is called once, before anything
// else of this file, which sets no policy until this has found that it may.
int cairo_sched_batch_probe(void);

// Gives the thread tid the batch policy if it has the normal one: 1 when it
// was changed, 0 when it was left alone (it has another policy, it has
// ended, or the number is no thread of this process), and the kernel's
// errno, negative, when it refused.
int cairo_sched_batch_thread(int tid);

// Whether the calling thread still has the normal policy once every thread
// that /proc listed was given the batch one: the list was not this
// process's own.
int cairo_sched_batch_missed(void);

// Gives the calling thread the normal policy back if it has the batch one,
// from this file or from whoever started the server.
void cairo_sched_normal_self(void);

#endif
