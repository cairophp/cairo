## What changes

Three things about a descriptor that fibers of one thread share, as a framework's one Redis or queue connection per worker is shared.

**A descriptor closed while a fiber waits on it.** A fiber that waits is parked in the middle of a read or a write, of PHP's own or of a library's, which holds what belongs to the descriptor. When another fiber closed it (`fclose()`, a client written in C that gives its connection up after a failed read, an extension that drops its connection), the kernel dropped the descriptor from the thread's epoll, so the waiting fiber woke only at its timeout, or never, and what its call still used was freed under it.

The thread now knows the waits on sockets that are under way: a struct on the stack of each waiting fiber, in `sockets.c`. The binary's own `close()` asks for the one on its descriptor (`nb_closing()`, `Waits::closing()`, `cairo_wake_socket()`). That wait ends and says so: a stream's read reports the end of the stream, a read of a pipe or of a socket that PHP code holds fails with `ECANCELED`. The descriptor is closed, and the fiber that closed it goes on only after the other has left its call (`nb_closed()`, `Waits::closed()`), so nothing is freed under it. One mechanism covers socket streams, pipes and the sockets that PHP code reads (ext-sockets), in fiber, isolated and classic mode. A `close()` with no fiber waiting reads one thread-local pointer.

A fiber that waits inside a library for the library's own connection is left alone. Woken there, the library's code would give the connection up a second time, while the fiber that closes is in the middle of doing so. Its wait goes on to its own end, as on `main`.

**A woken fiber that finds its bytes taken.** A fiber that was woken for a socket, and found that another fiber had read what came, fell through to PHP's own read, which waits for the socket with the whole thread for the stream's timeout. It now tries again and waits again in its fiber, and so does a write.

**A shared connection where an extension's calls overlap is reported.** A listed call that is about to wait on a descriptor another fiber waits on is refused, as before. The log now names the function and the extension and says what to do (a connection for each fiber, or calls that take turns).

## Options compared

| Option | Security | Efficiency | Readability | |
|---|---|---|---|---|
| The core knows the waits, and `close()` ends the one on its descriptor and waits for its fiber | Nothing is freed under a fiber, for every descriptor that PHP's own code waits on | A struct on the waiting fiber's stack, linked and unlinked per wait: no allocation, no system call. `close()` reads one thread-local pointer when nobody waits | One mechanism: about 90 lines of C in the core, 40 in the generic waits, 45 of PHP | **Chosen** |
| A close of their own for the hooked socket streams (the first version of this pull request) | Socket streams only: a pipe and an extension's socket stay as they were | The same | About 150 lines of C for one kind of descriptor, and it shut the socket down, which a duplicate of the descriptor would feel | Lost: replaced by the row above |
| Pin the stream while a fiber waits in it, so PHP's close returns early | Fails open: the close is dropped without a word, and a client in C leaks its stream and socket each time | No cost | Smallest | Lost: the waiting fiber is still not woken |
| Refuse the close | | | | Not possible: a close cannot fail in a way that keeps what it frees |

## What it does not change

- A close where fibers cannot switch (a destructor that the garbage collector runs) is as before.
- A close under a fiber that waits inside a library is as before (above).
- An extension that is not written for calls that overlap on one connection is still not safe to share at `concurrent: true`: its own code runs in both fibers. The docs say which level each extension takes.

## Tests

Native build, PHP 8.5.12 ZTS, MariaDB and PostgreSQL. The whole suite: 497 passed, none failed, `TestStaticBinary` skipped (it needs the static binary).

New, each on one PHP thread:

- `TestSocketClosedUnderAReadEndsTheRead`: the read ends at the close, not at the stream's timeout, and the server answers afterwards.
- `TestSocketWaitGoesOnWhenTheAnswerWasTaken`: two fibers read one connection; a 0.4 s sleep beside them takes 0.4 s.
- `TestSharedConnectionOfAClientInCIsClosedUnderAReader`: a function of the test extension reads a line in C and frees the stream when its read fails, as a client in C does. Skipped where the test extension cannot be built or loaded (the static binary).
- `TestDescriptorClosedUnderAWaitEndsTheWait`: a pipe of a child process, and a socket of ext-sockets listed with `concurrent: true`.
- `TestConnectionClosedUnderALibrarysWaitLeavesItAlone`: a function of the test extension waits in `poll()` for a connection that another fiber closes; its wait goes on to its timeout. Passes on `main` too: it keeps the close from reaching a library.
- `TestSharedConnectionOfAConcurrentExtensionIsReported`: the log line.

Each of the first four fails on `main`. Cairo's C built with `-fsanitize=address` is clean on the socket, pipe, listed-extension and TLS tests. A close under a reader and under a writer was also run by hand in fiber, isolated and classic mode.

Docs: cairophp/docs#59 (the page of the levels each extension takes) gets the lines on shared connections.

🤖 Generated with [Claude Code](https://claude.com/claude-code)

https://claude.ai/code/session_01SEUtpRwG9GvBT1F4iKj1CS
