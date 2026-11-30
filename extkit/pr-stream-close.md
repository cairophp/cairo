## What changes

Two faults of a socket stream that fibers of one thread share, as a framework's one Redis or queue connection per worker is shared.

**A stream closed while a fiber waits in it.** A fiber that waits in a read or a write of a stream is parked in the middle of PHP's own read, which holds the stream. When another fiber closed it (`fclose()`, or a client written in C that gives its connection up after a failed read), PHP freed the stream under the fiber that waited, and that fiber woke only at the stream's timeout. The hooked streams now have a close of their own (`cairo_sock_close()` in `socket_hook.c`): it shuts the socket down, which ends the wait at once with the end of the stream, and the fiber that closes waits until the other one has left the read (`Hooks::closing()`, `Hooks::left()`). Only then PHP frees the stream. In classic mode, where the request runs on the thread's own stack, the close runs the scheduler's loop until then.

**A woken fiber that finds its bytes taken.** A fiber that was woken for a socket, and found that another fiber had read what came, fell through to PHP's own read, which waits for the socket with the whole thread for the stream's timeout. It now tries again and waits again in its fiber, and so does a write.

## Options compared

| Option | Security | Efficiency | Readability | |
|---|---|---|---|---|
| The close ends the wait and waits for the fiber | No stream is freed under a fiber | A node on the waiting fiber's stack, linked and unlinked per wait: no allocation, no system call. A close with no fiber waiting reads one thread-local pointer | About 150 lines of C, two PHP methods | **Chosen** |
| Pin the stream while a fiber waits in it, so PHP's close returns early | Fails open: the close is dropped without a word, and a client in C leaks its stream and socket each time | No cost | Smallest | Lost: the waiting fiber is still not woken |
| One mechanism in the binary's own `close()`, for every descriptor | The same as the first, for pipes too | A lookup on every `close()` of the process | Touches the core's epoll and the generic waits, and has no stream to wait for | Lost for this change: larger, and not needed for sockets |
| Refuse the close | | | | Not possible: a stream's close cannot fail, PHP frees the stream after it |

## What it does not change

- Streams that are not sockets.
- A close where fibers cannot switch (a destructor that the garbage collector runs) is PHP's own, as before.
- `socket_hook.c` is 835 lines after this: past the aim of 800, under the limit of 1,200.

## Tests

Native build, PHP 8.5.12 ZTS, MariaDB and PostgreSQL. The whole suite: 489 passed, none failed, `TestStaticBinary` skipped (it needs the static binary).

New, each on one PHP thread, and each fails on `main`:

- `TestSocketClosedUnderAReadEndsTheRead`: the read ends at the close, not at the stream's timeout, and the server answers afterwards.
- `TestSocketWaitGoesOnWhenTheAnswerWasTaken`: two fibers read one connection; a 0.4 s sleep beside them takes 0.4 s.
- `TestSharedConnectionOfAClientInCIsClosedUnderAReader`: a function of the test extension reads a line in C and frees the stream when its read fails, as a client in C does. Skipped where the test extension cannot be built or loaded (the static binary).

Cairo's C built with `-fsanitize=address` is clean on the socket and TLS tests with this change. A close under a reader and under a writer was also run by hand in fiber, isolated and classic mode.

No docs change: nothing of the API changes.

🤖 Generated with [Claude Code](https://claude.com/claude-code)

https://claude.ai/code/session_01SEUtpRwG9GvBT1F4iKj1CS
