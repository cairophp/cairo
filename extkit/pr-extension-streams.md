## What changes

A stream that a listed extension hands to PHP now waits on the fiber when PHP's stream functions read or write it, where the extension is listed with `concurrent: true`.

An ssh2 channel is a PHP stream. Its output is read with `stream_get_contents()` or `fread()`, which are PHP's functions and not the extension's, while the extension's library waits below them on the connection that `ssh2_connect()` made. PHP's stream functions are on the list for pipes only, so that read held the PHP thread for as long as the command ran.

`connect()` inside a function of a listed extension now remembers the entry for the socket, until the descriptor is closed (`nb_connected()`, one byte per descriptor of the thread). A `recv()`, `send()`, `read()`, `write()` or a `poll()` of that one socket that comes from one of PHP's stream functions goes by that entry (`listed_on()`), and parks the fiber as a call of the extension would.

## Where it still waits with the thread

- An extension that takes turns. The gate would have to be passed before the library runs, and PHP does not know whose stream it reads until the library is already in the middle of its call. So the answer for ssh2 is `concurrent: true` with a connection for each fiber.
- A library that waits in `select()` or in a `poll()` of several descriptors below the stream function.
- A socket that the extension did not connect itself in one of its functions.
- A stream function that is not on the list for pipes. On it are `fread()`, `fgets()`, `fwrite()`, `stream_get_contents()` and `file_put_contents()`.

## Options compared

| Option | Security | Efficiency | Readability | |
|---|---|---|---|---|
| Remember which entry connected a socket, and go by it below PHP's stream functions | Only a socket that a listed extension connected, only at `concurrent`, where the app has said that the library's calls may overlap on a thread | One byte per descriptor, written at `connect()` and at `close()`. A stream function's call reads it only when the stream function is the one running | About 60 lines of C in the files of the generic waits | **Chosen** |
| Wrap PHP's stream functions so that they pass the extension's gate | Would cover taking turns too | Every `fread()` and `fwrite()` of the process would first ask whose stream it has, also for files and sockets of PHP's own | PHP's stream layer has no one place that says which extension made a stream | Lost |
| Say it in the docs only | | The thread stands still for the length of every command | No code | Lost: reading a command's output is what ssh2 is used for |

## Tests

Native build, PHP 8.5.12 ZTS, MariaDB and PostgreSQL. The whole suite: 503 passed, none failed, `TestStaticBinary` skipped (it needs the static binary).

New: `TestStreamOfAListedExtensionWaitsOnTheFiber`, on one PHP thread. A function of the test extension connects a socket and hands PHP a stream with read and write functions of its own over it, as ssh2 does. Five fibers each read an answer that takes 0.3 s: together about 0.3 s, with the thread free. It fails without the change (1.5 s, the thread held) and is skipped where the test extension cannot be built or loaded (the static binary). Cairo's C built with `-fsanitize=address` is clean on the new test and the generic waits.

With the real extension (ssh2 1.6.1 in the native image, PHP 8.5.13, a command that takes 0.3 s): at `concurrent: true` reading the command's output held the thread for 0.3 s before and for 3 to 5 ms now, and five fibers with a connection each take 0.5 s (0.8 s before), the time of one. Forty at once, five times in a row, took 1.1 to 1.2 s with every answer right. Taking turns it is as before. The other extensions of the kit measure as before.

Docs: cairophp/docs, branch `claude/project-thread-0t9oss-extension-streams`: ssh2 becomes a yes at `concurrent: true`. Its pull request follows cairophp/docs#59, which adds that page.

🤖 Generated with [Claude Code](https://claude.com/claude-code)

https://claude.ai/code/session_01SEUtpRwG9GvBT1F4iKj1CS
