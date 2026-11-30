## What changes

An object of a listed extension that waits when PHP frees it now waits on its fiber.

A library that says goodbye to its server when its connection object goes (amqp closes its connection with one more round trip, mongodb's client ends its session) waits inside the object's free handler. That handler runs from wherever the last reference went: `unset()`, the end of a function, the end of the request. So no function of the extension is running at that moment, the wait belonged to no entry of `nonBlocking()`, and it held the PHP thread for one round trip.

The free handlers of a listed extension's classes are now wrapped (`nonblock_free.c`). A class does not say which handlers its objects have, an extension sets them in its `create_object`, so the binary stands in front of the class's `create_object` and wraps the free handler of a table of handlers when it first sees an object with it. While such a handler runs:

- the waits of its fiber are the entry's (`nb_freeing()`, which `nb_listed()` asks first), so they park the fiber;
- an entry that takes turns is entered first (`nb_enter()`, `nb_leave()`, factored out of `nb_turn()`), so the library still sees one call at a time on a thread;
- an exception that is on its way is kept aside for the length of the handler, as PHP does for a destructor (`pending.h`, shared with the gate and with the close of a descriptor).

It applies to an entry that names a whole extension (`'amqp'`, `'mongodb'`), and to classes of an app that extend the extension's.

## Where the object still waits with the thread

- In the garbage collector. It frees what it found with its buffer half done, so no fiber may run in the middle of it.
- In a fiber that PHP is closing, where PHP lets no fiber switch, and with an `exit()` on its way.
- On the thread's own stack (classic mode), as every wait there.
- A `__destruct()` written in PHP is not concerned: its calls are the extension's functions, which were covered already. What a resource does when it is freed is not covered.

## Options compared

| Option | Security | Efficiency | Readability | |
|---|---|---|---|---|
| Wrap the free handlers of the listed extension's classes | The wait is counted only while the handler of that object runs in that fiber and frame. Where a fiber cannot switch, the handler runs as before | Making and freeing an object of a listed class: 25 ns before, about 62 ns after (2 million objects). No cost for any other class | One file, 237 lines of C, one table that is written at start and when a class first makes an object | **Chosen** |
| Go by the code that calls: a wait that comes from the extension's own code segment is the extension's | Every wait of the library is moved, the reviewed ones and the others, and the gate of an entry that takes turns is passed by nobody | A lookup of the caller's address for every waiting call of the process | Does not work in the static binary, nor for a library the extension links to | Lost |
| Say it in the docs only | | The thread stands still for one round trip per connection: 0.3 s on a link of 0.3 s | No code | Lost: mongodb has no call that closes a client, so an app cannot say goodbye itself |

## Tests

Native build, PHP 8.5.12 ZTS, MariaDB and PostgreSQL. The whole suite: 502 passed, none failed, `TestStaticBinary` skipped (it needs the static binary).

New: `TestObjectThatWaitsWhenItGoesSuspendsOnlyTheFiber`, on one PHP thread. A class of the test extension says goodbye to its server and waits for the answer in its free handler. Five fibers each free one: together they take the time of one at `concurrent: true` and with the thread free meanwhile, also when the object goes because an exception is thrown, and for a class of the app that extends it. Taking turns they take five times as long, with the thread free. It fails without the change (the thread stood still for 1.4 s) and is skipped where the test extension cannot be built or loaded (the static binary).

By hand: an object that the collector frees, a request whose deadline ends the wait inside the free handler, classic mode, and a server that stops while an object waits. Cairo's C built with `-fsanitize=address` is clean on the new test, the generic waits and classic mode.

With the real extensions (amqp 2.2.0 and mongodb 2.5.9 in the native image, PHP 8.5.13, on a link of 0.3 s a round trip): freeing a connection held the thread for 0.3 s before and for 0 to 4 ms now, taking turns and at `concurrent: true`. Five fibers with a connection each at `concurrent: true` take 2.4 s with amqp (3.6 s before) and 0.9 s with mongodb (2.1 s before), each the time of one. Forty at once, five times in a row, all got their own answer. The other extensions of the kit (redis, memcached, ssh2, gearman, rdkafka) measure as before.

Docs: cairophp/docs, branch `claude/project-thread-0t9oss-free-handlers`: the rows of amqp and mongodb lose their exception, and the limit that is left (the collector) is said. Its pull request follows cairophp/docs#59, which adds that page.

🤖 Generated with [Claude Code](https://claude.com/claude-code)

https://claude.ai/code/session_01SEUtpRwG9GvBT1F4iKj1CS
