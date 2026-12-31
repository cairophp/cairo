# PHP API

Every class and function of Cairo's PHP API in v0.21.1, with the first
line of its documentation. The same text is in your IDE once
[the stubs](ide.md) are installed (`composer require --dev cairophp/stubs`),
with the examples and the exceptions each one throws. The pages of this
reference show them at work.

This page is generated from the stubs: `python3 site/api.py cairo.php v0.21.1 > api.md`.

## Cairo

Functions:

- `function select(array $cases, ?float $timeout = null): array`  
  Wait on several channel operations and do the first one that can go, as Go's select. Each case is a Channel (receive) or [Channel, value] (send); keys name the cases. Returns [key, value, ok]: the received value (null for a send), and ok false when a receive found the channel closed (a context's done() channel included). When several cases are ready, one is picked at random.
- `function async(callable $fn): Task`  
  Run $fn concurrently in its own fiber, under the current context. It runs until its first suspension, then async() returns. Where no scheduler runs (an offload() job, a shutdown function of a script), $fn runs to its end before async() returns.
- `function await(Task $task): mixed`  
  Wait for a task; rethrows its exception.
- `function all(array $tasks): Task`  
  A task that finishes when all $tasks finish, with their results in the same order (keys kept).
- `function sleep(float $seconds): void`  
  Sleep without blocking the thread: the fiber suspends, and the thread runs other fibers until the time is up. Throws Context\DeadlineExceeded or Context\Canceled if the request's context ends first.
- `function keepTurn(): void`  
  Keeps the calling fiber's turn until it next waits: its time slice does not end before (App::timeSlice()), so no other request of the thread runs between here and that wait. For the few statements that read and then write something the thread's requests share (a static, an object that outlives the request) and count on running together.
- `function go(callable $fn, mixed ...$args): void`  
  Start $fn(...$args) as a task: it runs in a fiber of its own on this thread, under a child of the current context, until its first wait, and then go() returns. Nothing is returned, as in Go: a task sends its result on a Channel, and code waits for tasks with a Sync\WaitGroup or a Sync\Group.
- `function offload(OffloadTask|string|array $fn, mixed ...$args): mixed`  
  Run CPU-heavy work on the offload thread pool, so this request thread keeps serving other fibers. The calling fiber suspends until it is done.
- `function handle(string $name, callable $handler): void`  
  Declares a handler that the app's Go code calls by name, with cairo.Call(ctx, 'orders.paid', $in, &$out): a consumer of a queue or a timer that Go runs (cairo.OnStart) and whose work is PHP's. A program (`cairo run`) calls it before its servers start.
- `function defer(callable $fn, mixed ...$args): void`  
  Run $fn(...$args) when the function that this call is written in ends: after its return value is known, when an exception leaves it, and also when its request is stopped at its deadline, where PHP runs no finally block. The last deferred runs first. The arguments are taken now, as in Go. What the function's parameters and variables hold is let go of after that (at the deadline, and in an arrow function, in PHP's own order: name what $fn needs in it).

### Cairo\App

`class App`

- `maxInFlight(int $requests): static`  
  Backpressure: at most $requests requests in flight per request thread (0, the default, means no cap). Further requests wait in Go, which costs a goroutine, not PHP memory, until one finishes or their context ends. Use it when each request holds a lot of memory.
- `maxRunning(int $threads): static`  
  Isolated mode with more threads than CPUs: at most $threads request threads run a request at a time (0, the default: all of them). A thread that waits with its request (a database, an HTTP call, a sleep) gives its place to a request that waits for one, so an app can have the many threads that its waits want without having them all compute at once, which is what makes the slowest requests slower. Give it about the number of CPUs. A thread that wakes goes on at once, whatever runs then: $threads bounds the requests that begin, not the ones that come back from a wait. A call that waits where Cairo does not see it (an extension that is not on the non-blocking list) keeps its place meanwhile. No effect in fiber mode, and none in classic mode, where PHP's own waits hold their thread.
- `newestFirstAfter(float $seconds): static`  
  Overload: which request goes next while more of them wait than the server can run. Requests wait for a PHP thread in isolated and classic mode, and for a place of maxInFlight() in fiber mode, and the one that has waited longest goes first. Once that one has waited $seconds (0.1 by default), the newest goes first instead, until the oldest is younger again: under overload the oldest is the one closest to its client's own timeout, and a server that serves them in order answers nobody in time. Every fourth turn stays the oldest's, for the clients that wait for their answer, unless requests leave the queue because their clients gave up. 0 keeps the order of arrival.
- `maxQueueWait(float $seconds): static`  
  Overload: a request that has waited $seconds for a PHP thread (isolated and classic mode) or for a place of maxInFlight() is not run. Its client gets a 503 with Retry-After, a gRPC call UNAVAILABLE, right then. 0, the default, lets it wait until its deadline, or until its client leaves.
- `maxRequests(int $n): static`  
  Replace a request thread with a fresh one after it has served $n requests (0, the default, never). The old thread finishes the requests it holds first, so none fail. Use it to bound slow leaks.
- `maxMemory(int|string $limit): static`  
  Replace a request thread with a fresh one once, after a request, its PHP memory use (memory_get_usage()) is at least $limit: bytes, or a string such as '256M' (0, the default, never).
- `maxTotalMemory(int|string $limit): static`  
  Fiber mode: how much memory the PHP threads may have together before requests wait: bytes, or a string such as '1G' (0: they never wait). The default is three quarters of the container's memory, or of the machine's. Past it a thread that has requests under way begins the next one once one of them has ended.
- `timeSlice(float $seconds): static`  
  Time slices, in fiber mode: a request whose code has computed for $seconds without waiting (0.005 by default, 0.001 at least; a thread that waits for its CPU or sits in one call does not count as computing) gives way to the other requests of that thread, and goes on once they have had their turn, after $seconds at the latest. From then on, until it waits, its slices are a quarter of $seconds (0.001 at least): it has shown that it computes. Without them a request that computes for a second keeps every request that shares its thread waiting for that second. The code is not told: it goes on where it was, as after a wait. It gives way only where nothing but its own PHP code is under way, so not inside the comparison of a usort(), an autoloader, __get() or a file that include_once is running, not inside one long call of a C function, and not while an error handler that it set since its last wait is on; a slice that is over inside __get() or another call that PHP made by itself ends once that has returned (from PHP 8.4). Code that reads and then writes what the thread's requests share, and counts on no other request running in between, keeps its turn with Cairo\keepTurn(). 0 turns them off: a request then has its thread until it waits or ends. `cairo serve --time-slice` overrides it.
- `sharedLimits(?int $names = null, int|string|null $value = null, int|string|null $memory = null): static`  
  The limits of what the PHP threads share by a name (Cairo\Sync\Atomic, Cairo\Sync\Map). It is memory outside PHP's memory_limit, so it is bounded, and a call that would pass a limit throws: $names of each kind (1,024 unless set, 65,536 at most; \OverflowException), $value bytes for one value with its key (1 MiB unless set, 1 KiB to 1 GiB; \LengthException) and $memory bytes for all values together (64 MiB unless set, 1 MiB at least; \OverflowException). A size is bytes, or a string such as '256M'. Call it before the first value is shared: the limits are the process's, set once, and a reload that names others is another declaration.
- `recycleLimits(): array`
- `http(?string $listen = null): Http\Server`  
  An HTTP server on $listen (":8080", "127.0.0.1:8080"). The one cairo.yml declares on $listen, or with no $listen its first, is returned as the file set it up, for server.php to add its routes.
- `grpc(?string $listen = null): Grpc\Server`  
  A gRPC server on $listen (":50051"). The one cairo.yml declares on $listen, or with no $listen its first, is returned as the file set it up, for server.php to add its services.
- `configured(string $setter): bool`  
  Whether cairo.yml sets what $setter sets, or on an App, for 'http' and 'grpc', whether it declares such a server (which http() and grpc() with no address return): for a framework's runner, which then leaves it to the file.
- `__construct()`  
  An App starts from what cairo.yml sets, when the server has one.
- `threads(int|string $threads): static`  
  Number of PHP threads: 'auto' or a number. 'auto', the default, is one for each CPU the process may use: the machine's CPUs, or in a container with a CPU limit the limit, rounded up (2 at least). Each thread boots the app, so name a number where memory is the limit.
- `offloadThreads(int|string $threads): static`  
  Number of PHP threads for Cairo\offload() jobs: 'auto' (one for each CPU the process may use, as threads() counts them) or a number. With 'auto', the default, an offload thread runs server.php when its first job comes, so an app that never calls offload() does not boot on them. Name a number and they run it as the server starts, as the request threads do.
- `concurrency(string $mode): static`  
  'fibers' (the default): each PHP thread runs many requests at once. 'isolated': each thread runs one request at a time, for apps that keep request state in globals or singletons. Isolated requests also get $_GET, $_POST, $_COOKIE, $_SERVER and $_REQUEST, and may echo their output and call header() instead of returning a Response. 'classic': isolated, and each request also has a PHP request of its own, as under PHP-FPM: what a request defines (functions, classes, constants, globals, included files) is gone for the next one. For apps that are a set of scripts, such as WordPress (see Http\Server::scripts()).
- `serve(): void`  
  Declares this app's servers and serves them on this PHP thread, returning when the thread is told to stop. For a framework's runner, called from the file that cairo serve runs, which then never returns an App (cairophp/symfony-runtime: Symfony's front controller ends the script with exit(0) once the runner returns). A server.php that returns its App does not call it.
- `detectBlocking(float $seconds = 0.1): static`  
  Development aid: log, with its stack, any request that keeps its PHP thread busy for more than $seconds without waiting on Cairo (a CPU loop, or a blocking call Cairo does not hook), since every other request on that thread waits meanwhile. 0 (the default) turns it off. Isolated mode, where blocking is expected, is not reported.
- `detectLeaks(bool $on = true, array $ignore = []): static`  
  Development aid: log the static properties that hold request state but are not request-local (see Cairo\RequestLocal), so one request could read another's value.
- `detectRaces(bool $on = true, array $ignore = []): static`  
  Development aid: watch the properties that the tasks of a thread share, static ones and those of an object that more than one task uses, and log the ones that they race for, with the three lines of code that make the race.
- `slowRequests(float $seconds = 1.0): static`  
  Log every request that takes longer than $seconds, with where its time went, measured in Go with no code in the app.
- `heavyRoutes(float $seconds = 0.05): static`  
  Log a warning for each route that runs PHP for longer than $seconds without yielding (a CPU loop, a big json_encode, image work), since every other request on its thread waits meanwhile.
- `tracing(?string $service = null, ?string $endpoint = null, ?float $sample = null): static`  
  Trace every request and gRPC call with OpenTelemetry and send the spans to a collector with OTLP over HTTP. A request that arrives with a W3C traceparent header continues that trace. PHP gets the request's span as $ctx->value('traceparent') in its handler, and as the traceparent header of an HTTP request, to pass on in its own calls or to continue with an OpenTelemetry SDK of its own; calls through Cairo\Grpc\Client carry it by themselves.
- `resetAfterRequest(object|callable ...$things): static`  
  Things to reset after every request in isolated mode: objects with a reset() method (Cairo\Resettable, Symfony's ResetInterface) or callables. Use it for services that keep per-request state.
- `hooks(int $flags): static`  
  Which blocking PHP functions suspend the fiber instead of blocking the thread: Hook::ALL (the default), Hook::NONE, or Hook::* flags.
- `nonBlocking(array $extensions, bool $concurrent = false, int $max = 0, bool $perConnection = false): static`  
  Make the waits of more extensions suspend the fiber instead of blocking the thread: their poll(), select(), recv(), read(), connect() and waitpid() calls, file locks and syncs. An entry is an extension's name ("memcached"), one of its functions ("sockets:socket_read", "redis:Redis::get") or a PDO driver ("pdo:sqlite").
- `blocking(array $extensions): static`  
  Leave the waits of these extensions to block the thread, as PHP's own do: each entry (named as for nonBlocking()) is on no list, neither the one of loaded extensions nor Cairo's own nor nonBlocking()'s. For a library that misbehaves when its waits suspend the fiber. Hook::LOADED turns the whole list of loaded extensions off: hooks(Hook::ALL & ~Hook::LOADED).
- `handle(string $name, callable $handler): static`  
  Declares a handler that the app's Go code calls by name, with cairo.Call(ctx, 'orders.paid', $in, &$out): a consumer of a queue or a timer that Go runs (cairo.OnStart) and whose work is PHP's.

### Cairo\Resettable

`interface Resettable`: A service that keeps per-request state; see App::resetAfterRequest().

- `reset(): void`

### Cairo\Config

`class Config`: The settings of the whole program.

- `static threads(int|string $threads): void`  
  PHP threads that run requests: 'auto' (the default) or a number. 'auto' is one for each CPU the process may use, CPU affinity and a container's limit counted. With 1 in fiber mode the requests run on the program's own thread and share its variables; with more, each thread has a copy of what the handlers use. `cairo run --threads` overrides it.
- `static offloadThreads(int|string $threads): void`  
  PHP threads for Cairo\offload() jobs: 'auto' (the default, one for each CPU, each started by its first job) or a number, which start with the servers.
- `static concurrency(string $mode): void`  
  How a PHP thread runs requests. 'fibers' (the default): many at once. 'isolated': one at a time, for code that keeps a request's state in globals or singletons; it also has $_GET, $_POST, $_COOKIE and $_SERVER, and may echo and call header(). 'classic': isolated, and what a request defines (functions, classes, constants, globals) is gone for the next one, as under PHP-FPM. The program's own tasks run side by side in every mode.
- `static maxInFlight(int $requests): void`  
  At most $requests requests in flight for each request thread (0, the default: no cap). The others wait in Go, which costs no PHP memory. For requests that each hold a lot of memory.
- `static maxRunning(int $threads): void`  
  Isolated mode with more threads than CPUs: at most $threads of them run a request at a time (0, the default: all). A thread that waits with its request gives its place to another request. About the number of CPUs is a good value.
- `static newestFirstAfter(float $seconds): void`  
  Overload: requests that wait for a thread or for a place of maxInFlight() go oldest first until the oldest has waited $seconds (0.1 by default), and newest first from then on, because the oldest is the one whose client gives up first. 0 keeps the order of arrival.
- `static maxQueueWait(float $seconds): void`  
  Overload: a request that has waited $seconds for a thread or a place is not run. Its client gets a 503 with Retry-After, a gRPC call UNAVAILABLE. 0 (the default): it waits until its deadline.
- `static maxRequests(int $n): void`  
  Replace a request thread with a fresh one after $n requests (0, the default: never). It finishes the requests it holds first. The program's own thread is never replaced, so with threads(1) this does nothing.
- `static maxMemory(int|string $limit): void`  
  Replace a request thread with a fresh one once its PHP memory is at least $limit after a request: bytes, or a string such as '256M' (0, the default: never). As maxRequests(), it does nothing with threads(1).
- `static maxTotalMemory(int|string $limit): void`  
  How much memory the PHP threads may have together before requests wait: bytes, or a string such as '1G' (0: they never wait). The default is three quarters of the container's memory, or of the machine's. Past it a thread that has requests under way begins the next one once one of them has ended. In fiber mode only: in the others a thread has one request at a time.
- `static timeSlice(float $seconds): void`  
  Fiber mode: a request or a task that has computed for $seconds without waiting (0.005 by default, 0.001 at least) gives way to the others of its thread and goes on after them. Code that must not be interrupted between two steps keeps its turn with Cairo\keepTurn(). 0 turns time slices off. `cairo run --time-slice` overrides it.
- `static sharedLimits(?int $names = null, int|string|null $value = null, int|string|null $memory = null): void`  
  The limits of what the threads share by a name (Sync\Atomic, Sync\Map, Channel::named()), which is outside PHP's memory_limit: $names of each kind (1,024 unless set), $value bytes for one value with its key (1 MiB unless set) and $memory bytes for all of them (64 MiB unless set). A size is bytes, or a string such as '256M'. Call it before the first value is shared.
- `static slowRequests(float $seconds = 1.0): void`  
  Log every request that takes longer than $seconds, with where its time went: database, HTTP calls, sleeps, PHP itself. 0 (the default) turns it off.
- `static heavyRoutes(float $seconds = 0.05): void`  
  Log each route that runs PHP for longer than $seconds without waiting, at most once a minute: work for Cairo\offload(). Fiber mode only. 0 (the default) turns it off.
- `static detectBlocking(float $seconds = 0.1): void`  
  Development aid: log, with its stack, what keeps a PHP thread busy for more than $seconds without waiting on Cairo, while the servers run: a CPU loop, or a blocking call that Cairo does not hook. 0 (the default) turns it off.
- `static detectLeaks(bool $on = true, array $ignore = []): void`  
  Development aid: log the static properties that keep a request's state for the next one. $ignore names those that may ('App\Cache::$rows'). It reads every static after each request: keep it off in production.
- `static detectRaces(bool $on = true, array $ignore = []): void`  
  Development aid: log the properties that tasks of a thread race for, with the lines of code that make the race. A program that found one exits with status 66. The detector has to be there before PHP compiles any code, so the first call starts the program again with it: make it the first line, or use `cairo run --race`, which needs no code. --race=false turns it off.
- `static tracing(?string $service = null, ?string $endpoint = null, ?float $sample = null): void`  
  Trace every request and gRPC call with OpenTelemetry. What is null comes from the standard variables of the environment (OTEL_SERVICE_NAME, OTEL_EXPORTER_OTLP_ENDPOINT, OTEL_TRACES_SAMPLER); tokens belong there, not in code.
- `static resetAfterRequest(object|callable ...$things): void`  
  Things to reset after every request in isolated mode: objects with a reset() method (Cairo\Resettable, Symfony's ResetInterface) or callables.
- `static hooks(int $flags): void`  
  Which blocking PHP functions suspend the task instead of blocking its thread: Hook::ALL (the default), Hook::NONE, or Hook::* flags.
- `static nonBlocking(array $extensions, bool $concurrent = false, int $max = 0, bool $perConnection = false): void`  
  Make the waits of more extensions suspend the task instead of blocking the thread. An entry is an extension's name ("memcached"), one of its functions ("redis:Redis::get") or a PDO driver ("pdo:sqlite"). The tasks of a thread take turns in it: one at a time, or with $perConnection one on each connection. With $concurrent they are inside it at the same time, at your own risk, and $max bounds how many. The extensions that are known to block are listed without a line here (Hook::LOADED).
- `static blocking(array $extensions): void`  
  Leave the waits of these extensions to block the thread, as PHP's own do: for a library that misbehaves when its waits suspend the task. An entry is named as for nonBlocking().
- `static configured(string $setter): bool`  
  Whether cairo.yml sets what $setter sets ('threads'), or, for 'http' and 'grpc', whether it declares such a server (which a server made with no address is): for code that has a default of its own and leaves to the file what the file sets. Ask it before the first serve(), as you would set the setting.
- `static mode(): string`  
  How the servers will run their requests, as concurrency(), cairo.yml or the default has it by now: 'fibers', 'isolated' or 'classic'. For code that makes the handlers and does it another way in another mode, or for a handler that asks how it runs.

### Cairo\Context

`class Context`: What the current fiber runs under: a deadline, a cancellation and values, as Go's context.Context is for a goroutine.

- `static current(): self`  
  The context of the running code: its request's or its async() task's, or the one that run() has made current.
- `static set(string $key, mixed $value): void`  
  Store a value for the current fiber and the async() tasks it starts.
- `static get(string $key, mixed $default = null): mixed`  
  The value for $key in this fiber or its parents, or $default.
- `static has(string $key): bool`
- `static getOrSet(string $key, callable $make): mixed`  
  The value for $key; when there is none, store and return $make().
- `static defer(callable $fn): void`  
  Run $fn when the current fiber ends (last deferred runs first). For a request, that is after its response was sent. Under a context of run() too: the fiber is what ends, not that context.
- `deadline(): ?\DateTimeImmutable`  
  The time of day at which the context ends, as the system's clock has it now, or null when it has no deadline.
- `remaining(): float`  
  Seconds left before the deadline, or INF when there is none.
- `err(): ?Context\ContextException`  
  Why the context ended (it, or a context it derives from), or null while it is live.
- `value(string $key, mixed $default = null): mixed`  
  A value Go middleware attached to the request, such as 'request_id' from Middleware::requestId(). Values PHP code stores are read with Context::get().
- `withTimeout(float $seconds): self`  
  A child context that ends $seconds from now, or earlier if this one ends. Run code under it with run(): every Cairo call it makes (HTTP, gRPC, sockets, SQL, sleep, channels, async() tasks) ends with it. A time of thirty years or more (INF, PHP_INT_MAX) is no deadline: the context then ends when this one does or when it is canceled, as one of withCancel() does.
- `withDeadline(\DateTimeInterface|float $at): self`  
  Like withTimeout(), with an absolute time.
- `withCancel(): self`  
  A child context that ends when cancel() is called on it, or when this one ends.
- `withoutCancel(float $seconds): self`  
  A child context that does not end when this one does, for the cleanup that must still reach a server after a request was canceled or passed its deadline: giving back a lock, telling a peer goodbye. It ends $seconds from now, and keeps this one's values. Go's context.WithoutCancel(), with the time the cleanup may take: `$ctx->withoutCancel(2)->run(fn () => $lock->release())`.
- `cancel(): void`  
  End this context (and the ones derived from it): Cairo calls running under it throw Context\Canceled, and its done() channel closes. Only contexts made with withTimeout(), withDeadline() or withCancel() can be canceled.
- `run(callable $fn): mixed`  
  Run $fn with this context as the current one, in the current fiber; returns what $fn returns. `$ctx->withTimeout(0.5)->run(fn () => $client->get($url))`.
- `done(): Channel`  
  A channel that is closed when this context ends (deadline passed or canceled), for select(): `select(['job' => $jobs, 'done' => $ctx->done()])`. It never carries values.
- `throwIfDone(): void`

### Cairo\Channel

`class Channel implements \IteratorAggregate, \Countable`: A channel between fibers, as in Go: of one PHP thread when it is made with new, of every thread when it is asked for by a name (named()). send() waits until a receiver takes the value (or, with a capacity, until there is room), recv() waits for a value. Waiting suspends only the fiber, and also ends when the request's context ends (Context\DeadlineExceeded or Context\Canceled is thrown). After close(), receivers drain what is buffered, then get Channel\Closed; send() throws Channel\Closed.

- `send(mixed $value): void`  
  Send $value: waits until a receiver takes it, or with a capacity until there is room. Throws Channel\Closed on a closed channel.
- `recv(): mixed`  
  The next value: waits for one. Throws Channel\Closed once the channel is closed and drained.
- `static named(string $name, int $capacity = 0): self`  
  The channel that every PHP thread of the server shares under $name: what one thread sends, a fiber of any thread receives, each value once. The same name is the same channel wherever it is asked for, and the first to ask decides its capacity (another capacity for a name that is there is a \LogicException).
- `tryRecv(mixed &$value = null): bool`  
  Like recv() without waiting: false when no value is ready.
- `trySend(mixed $value): bool`  
  Like send() without waiting: false when the value cannot be taken now.
- `close(): void`
- `isClosed(): bool`
- `count(): int`  
  Values buffered now.
- `capacity(): int`
- `getIterator(): \Generator`  
  Receives until the channel is closed and drained.

### Cairo\Task

`class Task`: A unit of concurrent work started with async().

### Cairo\OffloadTask

`interface OffloadTask`: A job for offload() that carries its own input: the object is serialized, sent to an offload thread and run() there. Its class must be loadable on every thread (declared or autoloaded from server.php).

- `run(): mixed`

### Cairo\OffloadException

`class OffloadException extends \RuntimeException`: An offloaded job threw, and the message names the original exception class; or the offload thread stopped before the job was done.

### Cairo\Hook

`class Hook`: Runtime hooks: blocking PHP functions that suspend the current fiber instead of blocking the whole thread. See App::hooks().

- `const NONE = 0`
- `const SLEEP = 1`  
  sleep(), usleep(), time_nanosleep()
- `const SOCKETS = 2`  
  reads and writes on tcp:// and unix:// streams: mysqlnd (PDO MySQL, mysqli), Redis clients, fsockopen()
- `const CURL = 16`  
  curl_exec(): curl's socket waits suspend the fiber
- `const CONNECT = 4`  
  connects on tcp:// and unix:// streams, through Go's dialer (DNS included)
- `const DNS = 8`  
  gethostbyname(), gethostbynamel(), through Go's resolver
- `const PGSQL = 32`  
  PDO pgsql: libpq's waits for the server (queries, connects, COPY, large objects, getNotify()) suspend the fiber
- `const EXTENSIONS = 64`  
  the waits of what is on Cairo's list and App::nonBlocking()'s: poll, select, recv, read, connect, waitpid, file locks, ... suspend the fiber
- `const LOADED = 128`  
  with EXTENSIONS: the loaded extensions that are known to hold the thread are on the list with no line of the app (App::nonBlocking() says which)
- `const ALL = self::SLEEP | self::SOCKETS | self::CONNECT | self::DNS | self::CURL | self::PGSQL | self::EXTENSIONS | self::LOADED`

### Cairo\Middleware

`class Middleware`: Middleware that Go runs before a request reaches PHP. Declare it on a server, in order (the first one runs first).

- `static requestId(): self`  
  Keeps a valid incoming X-Request-Id (gRPC: x-request-id) or sets a new one; it is echoed on the response.
- `static accessLog(): self`  
  One log line per request: method, path, status, bytes, time, client, request id.
- `static maxBody(int $bytes): self`  
  Rejects request bodies larger than $bytes with 413. HTTP only.
- `static timeout(float $seconds): self`  
  Gives each request a deadline $seconds away (gRPC: the earlier of this and the client's). Past it, PHP code is stopped with Context\DeadlineExceeded even if it never waits on I/O, and the client gets 504 or DEADLINE_EXCEEDED.

### Cairo\Cache

`class Cache`

- `static purge(string ...$tags): void`  
  Drop the cached responses of every route whose ->cache() names one of $tags, on all servers of this process. Call it when the data behind those routes changes.

### Cairo\PoolTimeout

`class PoolTimeout extends \RuntimeException`: Cairo\Pool had no free connection within its acquire timeout.

### Cairo\Pool

`class Pool`: A per-thread pool of connections (PDO, Redis clients, sockets), so each fiber gets its own connection: a connection must never be used by two fibers at once.

- `get(): mixed`  
  The current fiber's connection: the same one on every call in this fiber, returned to the pool when the fiber ends (dropped if the request was cancelled; call discard() after a connection error). A child task from async() gets its own. Under Context::run() it is the fiber's as well, and stays so after: but once a context that was current there has ended (a withTimeout() that ran out), what the connection was in the middle of is unknown, so it is dropped and the next get() opens another.
- `with(callable $fn): mixed`  
  Borrow a connection for $fn only, then return it. When $fn throws, or the request was cancelled meanwhile, the connection is dropped instead: it may have been cut off in the middle of a reply.
- `put(): void`  
  Give the current fiber's connection back before the fiber ends.
- `discard(): void`  
  Drop the current fiber's connection (it broke); the pool may open a new one.
- `stats(): array`

### Cairo\Native

`class Native`: Calls a native function: code in a compiled language that the app built into its cairo binary (Go's `cairo.Func` and `cairo.QuickFunc`).

- `static call(string $name, array<int|string, mixed> $args = []): mixed`  
  Call the native function $name with $args and return its result.

### Cairo\NativeException

`class NativeException extends \RuntimeException`: A call of a native function that failed. `kind` says how: one of Cairo's own kinds, or the one the function gave its error (`cairo.Error{Kind: "not_found"}` in Go).

- `__construct(public readonly string $kind, string $message, ?\Throwable $previous = null)`

### Cairo\RequestLocal

`class RequestLocal`: Static properties that hold one request's state, such as the current tenant, user or app instance. A PHP thread runs many requests at once, so a plain static is shared by all of them: one request would read the value another one set. A registered static keeps a separate value for each request instead.

- `static register(string $class, string ...$properties): void`  
  Give each of $class's static $properties one value per request.

### Cairo\World

`class World`: Its own values for the static properties of the app's classes, for code that was written for one app per process. A framework's booted app keeps state in statics: its container, its facades, what its packages remember. A thread that runs several booted apps side by side, one for each request in flight, gives each app a world, and runs each request in the world of its app.

- `__construct()`
- `static keep(array $objects): int`  
  One booted app for all the requests of a thread. From now on each world has its own values for the declared properties of $objects too, and starts with what they hold now, as it starts with what the statics held when the first World was made. A thread boots its app once, outside every world, keeps the app's objects, and runs each request in a world on that one app.
- `__destruct()`
- `run(callable $fn): mixed`  
  Run $fn in this world and return what it returns. The code that called run() is back in its own world afterwards.
- `__serialize(): array`

### Cairo\Signal

`enum Signal : int`: A signal that the process gets from outside, and what brings it to a program: notify() has it sent on a channel, as Go's signal.Notify().

- `static notify(Channel $channel, self $signal, self ...$more): void`  
  From now on each of the signals that arrives is sent on $channel, and does nothing else: a program that takes TERM or INT ends by itself, once it has shut its servers down.

## Cairo\Channel

### Cairo\Channel\Closed

`class Closed extends \RuntimeException`: The channel was closed: no more sends, and nothing left to receive.

- `__construct()`

## Cairo\Context

### Cairo\Context\ContextException

`class ContextException extends \RuntimeException`

### Cairo\Context\DeadlineExceeded

`class DeadlineExceeded extends ContextException`

- `__construct()`

### Cairo\Context\Canceled

`class Canceled extends ContextException`

- `__construct()`

### Cairo\Context\TaskFailed

`class TaskFailed extends ContextException`: A task that the request started with go() let an exception out, which getPrevious() returns. Cairo has logged it, and the request's context has ended: this wait and every later one of the request throws. A handler can catch it and still answer; what must wait on the way out runs under Context::withoutCancel().

- `__construct(\Throwable $cause)`

### Cairo\Context\Deadlock

`class Deadlock extends ContextException`: Every task of the request waited for another one of them (on a channel, a lock, a WaitGroup, in await()) and no other code had what they waited for, so nothing could ever wake them: Go's "all goroutines are asleep - deadlock!". Cairo has logged where each task waited, and the request's context has ended: this wait and every later one of the request throws. Uncaught it is a 500.

- `__construct()`

## Cairo\Grpc

### Cairo\Grpc\Server

`class Server`

- `serve(): void`  
  Listens and serves: returns once the server has stopped, its last requests answered. For a program that `cairo run` runs: in the file itself, or in a task beside others (`go(fn () => $server->serve())`). The first serve() of the file starts the threads that answer, so every server is made before it, with its routes or services.
- `shutdown(): void`  
  Stops the server: it takes no more connections, answers the requests that it has, for as long as `--grace` allows, and then its serve() returns. Returns at that moment too, or sooner under `$ctx->withTimeout()`, which ends the wait and not the stop. For the program and its tasks, as serve() is.
- `use(\Cairo\Middleware $middleware): static`  
  Add Go-side middleware: requestId(), accessLog(), timeout(); see Cairo\Middleware.
- `proto(string $file): static`  
  A .proto file, for services that are registered by their names. Go compiles it at startup. A service with a generated interface needs none.
- `service(object|string $name, object|string|null $handler = null): static`  
  Serve a service. With the interface that `cairo gen` wrote, the class that implements it is enough, and no .proto file is needed at run time.
- `maxDuration(float $seconds): static`  
  Upper bound in seconds for any call, applied when the client sets a later or no deadline.
- `reflection(bool $on = true): static`  
  Answer server reflection (grpc.reflection.v1 and v1alpha), which tools like grpcurl use to call a server without its .proto files. It tells every client that reaches the port the services and messages of the app, so it is off unless asked for.
- `tls(string $certFile, string $keyFile): static`  
  Serve gRPC over TLS with the certificate in $certFile (PEM: the certificate, then its chain) and the private key in $keyFile. The files are read again when they change.

### Cairo\Grpc\Code

`class Code`: gRPC status codes.

- `const OK = 0`
- `const CANCELLED = 1`
- `const UNKNOWN = 2`
- `const INVALID_ARGUMENT = 3`
- `const DEADLINE_EXCEEDED = 4`
- `const NOT_FOUND = 5`
- `const ALREADY_EXISTS = 6`
- `const PERMISSION_DENIED = 7`
- `const RESOURCE_EXHAUSTED = 8`
- `const FAILED_PRECONDITION = 9`
- `const ABORTED = 10`
- `const OUT_OF_RANGE = 11`
- `const UNIMPLEMENTED = 12`
- `const INTERNAL = 13`
- `const UNAVAILABLE = 14`
- `const DATA_LOSS = 15`
- `const UNAUTHENTICATED = 16`

### Cairo\Grpc\Exception

`class Exception extends \RuntimeException`: Throw from a handler to return a gRPC status to the client.

- `__construct(int $code, string $message = '', ?\Throwable $previous = null)`

### Cairo\Grpc\ClientException

`class ClientException extends Exception`: The status of a call or a stream that Cairo\Grpc\Client made: thrown where the call was made. It is a Cairo\Grpc\Exception, but not a status for the caller of the handler that made the call: its text is the other server's, or names it (an address, a certificate's file). Left uncaught in a gRPC handler it ends the call with INTERNAL, as any exception that is not a status does, and goes to the log. To hand a status on, catch it and throw a Cairo\Grpc\Exception with what the caller may read.

### Cairo\Grpc\ServerStream

`class ServerStream implements \IteratorAggregate`: The stream of a streaming method being served. recv() returns the client's next message (a generated object when the service implements a generated interface, else a protojson array), or null once the client has finished; send() sends one reply. Generated interfaces type it as ServerStream<Request, Reply>.

- `recv(): mixed`
- `send(mixed $message): void`
- `getIterator(): \Generator`

### Cairo\Grpc\Service

`class Service`

- `__construct(public readonly string $name, public readonly string $proto)`

### Cairo\Grpc\Client

`class Client`: A gRPC client over grpc-go, for unary calls. Messages are protojson arrays (or generated message objects); Go encodes them with the descriptors of the given .proto files. `cairo gen` also writes a typed client per service (GreeterClient) that carries its descriptors.

- `call(string $method, mixed $request, array $options = []): mixed`  
  Calls a unary method and returns the reply as a protojson array. A status other than OK throws Cairo\Grpc\ClientException with its code.
- `invoke(string $method, mixed $request, array $options = []): Reply`  
  Like call(), with the reply's headers and trailers.
- `stream(string $method, array $options = [], ?string $class = null): ClientStream`  
  Opens a streaming call (client-streaming or bidirectional). $class is the generated reply class recv() builds, or null for arrays.
- `serverStream(string $method, mixed $request, array $options = [], ?string $class = null): ClientStream`  
  Starts a server-streaming call with its one request; read the replies with recv() or foreach.

### Cairo\Grpc\ClientStream

`class ClientStream implements \IteratorAggregate`: A streaming call made with Client::stream() or serverStream(), or a generated client's streaming method. send() and closeSend() for the requests, recv() for the replies (null at the end; a failed call throws Cairo\Grpc\ClientException). Iterating reads the replies. Generated clients type it as ClientStream<Request, Reply>.

- `__destruct()`
- `send(mixed $message): void`
- `closeSend(): void`  
  No more requests: the server sees the end of the client's stream. Returns once the requests that were sent are written.
- `recv(): mixed`
- `closeAndRecv(): mixed`  
  For client-streaming methods: end the requests and read the one reply.
- `close(): void`  
  Cancels the call if it is still running.
- `headers(): array`
- `trailers(): array`
- `getIterator(): \Generator`

### Cairo\Grpc\Reply

`class Reply`

- `__construct(public readonly mixed $message, public readonly array $headers, public readonly array $trailers)`

## Cairo\Http

### Cairo\Http\Server

`class Server`

- `serve(): void`  
  Listens and serves: returns once the server has stopped, its last requests answered. For a program that `cairo run` runs: in the file itself, or in a task beside others (`go(fn () => $server->serve())`). The first serve() of the file starts the threads that answer, so every server is made before it, with its routes or services.
- `shutdown(): void`  
  Stops the server: it takes no more connections, answers the requests that it has, for as long as `--grace` allows, and then its serve() returns. Returns at that moment too, or sooner under `$ctx->withTimeout()`, which ends the wait and not the stop. For the program and its tasks, as serve() is.
- `get(string $path, callable|array|GoRoute|RustRoute $handler): static`
- `post(string $path, callable|array|GoRoute|RustRoute $handler): static`
- `put(string $path, callable|array|GoRoute|RustRoute $handler): static`
- `patch(string $path, callable|array|GoRoute|RustRoute $handler): static`
- `delete(string $path, callable|array|GoRoute|RustRoute $handler): static`
- `route(string $method, string $path, callable|array|object $handler): static`
- `cache(float $ttl, float $staleWhileRevalidate = 0, array $vary = [], array $tags = []): static`  
  Let Go answer repeated GET requests to the route declared just before this call, without running PHP.
- `noTimeout(): static`  
  Middleware::timeout() does not apply to the route declared just before this call: for an answer that lasts as long as its client stays, as Response::events() does, or a long download.
- `streamBody(): static`  
  The handler of the route declared just before this call reads the request's body in pieces, with Request::read(), while the client sends it: an upload that is larger than memory, or a client that goes on speaking while it is answered. body() is empty then, a form is not parsed, and neither php.ini's post_max_size nor the server's read timeout applies: the handler says when it has read enough.
- `fallback(callable|array|object $handler): static`  
  Handle every request no other route or static path matches, with any method: a Cairo handler, a PSR-15 RequestHandlerInterface, a Symfony HttpKernelInterface or a Laravel HTTP Kernel (see Cairo\Http\Adapter). This is how a whole framework app runs on Cairo. A "GET /" route also matches every GET path, so leave it out then.
- `static(string $prefix, string $dir): static`  
  Serve the files under $dir at $prefix. Go serves them; no PHP runs. The rules are publicDir()'s: PHP sources and hidden files are never served, and paths cannot leave $dir, symlinks included. A directory is served by its index.html, never listed.
- `publicDir(string $dir): static`  
  Serve the files under $dir at their own paths, as a web server's document root does (Laravel's public/), and hand every other request to the routes. Go serves the files; no PHP runs. PHP sources and hidden files (.env, .git) are never served, but for a top-level .well-known (security.txt, ACME challenges), and paths cannot leave $dir, symlinks included.
- `scripts(string $dir, string $front = 'index.php'): static`  
  Serve the PHP scripts under $dir as a web server in front of PHP-FPM does, for apps that are a set of scripts (WordPress): /a/b.php runs b.php, /x.php/more runs x.php with PATH_INFO /more, a directory runs its index.php, and a path that names nothing runs $front, the front controller ($dir/index.php by default). The other files under $dir are served by Go, as publicDir() serves them; the source of a script never is, nor hidden files. Needs classic mode (Config::concurrency('classic'), or cairo run --mode classic): each request has a PHP request of its own. The script sees the superglobals, php://input, echo and header() as under PHP-FPM.
- `sendfile(string $dir, string $prefix = ''): static`  
  Let an answer name a file under $dir, which Go then sends in its place: Response::file(), or the header X-Sendfile with the file's path, as code written for Apache sets it. Symfony's and Laravel's file responses do after BinaryFileResponse::trustXSendfileTypeHeader(). With $prefix, the header X-Accel-Redirect and a URL path under it name the file too, as code written for nginx has it. Go sends the file with ranges and If-Modified-Since while the PHP thread goes on; a path cannot leave $dir, symlinks included.
- `compress(array $encodings = [], int $minBytes = 1024, array $types = [], array $levels = [], bool $skipPrivate = false): static`  
  Compress the answers for the clients that accept it (Accept-Encoding). Go does it, for everything this server answers: the routes, the files of static(), publicDir() and sendfile(), and a stream piece by piece, each flush() ending one.
- `maxBodies(int $bytes): static`  
  How many bytes of request bodies the server holds at once for PHP, in memory and as uploaded files: 256 MiB unless this says otherwise. A request that would pass it is answered 503 with Retry-After, so what clients send in parallel cannot grow the process or fill the disk without bound. One request's body is limited by php.ini's post_max_size, and a form by upload_max_filesize, max_file_uploads, max_input_vars, max_multipart_body_parts and file_uploads, as under PHP-FPM; its files are kept under upload_tmp_dir, in a directory that only the server can read.
- `use(\Cairo\Middleware $middleware): static`  
  Add Go-side middleware; see Cairo\Middleware.
- `metrics(string $path = '/metrics'): static`  
  Serve the process's metrics at $path in Prometheus' text format, and collect them: every HTTP request by method, route and status with how long it took (cairo_http_request_duration_seconds), the gRPC calls served (cairo_grpc_call_duration_seconds), the PHP threads (cairo_php_*), the Go runtime and the process. Go answers; no PHP runs. Without this call nothing is measured.
- `health(string $live = '/healthz', string $ready = '/readyz'): static`  
  Answer health probes without PHP. GET $live is 200 for as long as the process serves: a liveness probe. GET $ready is 200 once the PHP threads take requests and 503 from the moment the process is told to stop: a readiness probe. `cairo serve --drain 5s` keeps serving for that long after the signal, so a load balancer sees the 503 and stops sending before connections close.
- `timeouts(float $read = 0, float $write = 0, float $header = 10, float $idle = 120): static`  
  Time limits of a connection, in seconds (0: none). $read covers a request's head and body, $write the answer. $header bounds how long a client takes to send a request's head and $idle how long a kept-alive connection waits for its next request: they have defaults, so a client that sends nothing cannot hold a connection forever. With no $read, a body still has 60 seconds to arrive, unless its route reads it itself (streamBody()).
- `tls(string $certFile, string $keyFile): static`  
  Serve HTTPS with the certificate in $certFile (PEM: the certificate, then its chain) and the private key in $keyFile. Clients that ask for HTTP/2 get it. The files are read again when they change, so a renewed certificate needs no restart.
- `autoTls(array $domains, string $cacheDir, string $email = '', string $directory = ''): static`  
  Serve HTTPS with certificates that Let's Encrypt issues and renews for $domains. Calling this accepts the terms of service of the certificate authority.
- `h2c(): static`  
  Also accept HTTP/2 without TLS, from clients that start with it (a load balancer or a proxy set to do so). HTTP/1.1 stays. Not for a server with tls() or autoTls(), which has HTTP/2 already.
- `redirectHttp(string $listen = ':80'): static`  
  Also listen on $listen without TLS and send every request there to the same address on this server (308). For a server with tls() or autoTls().

### Cairo\Http\Request

`class Request`

- `method(): string`
- `path(): string`  
  The path, decoded ("/a b" for /a%20b). REQUEST_URI has it as the client wrote it.
- `param(string $name): ?string`  
  A route parameter, decoded. A path that puts a slash into one of a single part, or ".." into any, is a 404.
- `query(string $name): ?string`
- `header(string $name): ?string`
- `protocol(): string`  
  The request's protocol: "HTTP/1.1" or "HTTP/2.0".
- `secure(): bool`  
  Whether the request came to Cairo over TLS. Behind a proxy that ends TLS itself this is false: read the header the proxy sets.
- `body(): string`
- `read(int $max = 65536): ?string`  
  The next piece of the body, of $max bytes at most (1 MiB at most), on a route with streamBody(); null once the client has sent it all. Waits, its fiber only, for the client to send.
- `earlyHints(array $headers): void`  
  Sends 103 Early Hints ahead of the response, so that the browser can start on what the page needs while the handler makes it.
- `json(): mixed`
- `form(): array`  
  The form fields of a urlencoded or multipart/form-data body, nested by PHP's bracket rules ("tags[]", "a[b]"), like $_POST.
- `file(string $field): ?UploadedFile`  
  The first uploaded file sent as $field (or "$field[]"), if any.
- `files(): array`

### Cairo\Http\UploadedFile

`class UploadedFile`: A file from a multipart/form-data request. Its temporary file is removed after the request unless moved with moveTo() (or move_uploaded_file()).

- `readonly string $field`
- `readonly string $name`  
  The client's file name, without directories.
- `readonly string $type`
- `readonly int $size`
- `readonly string $path`
- `readonly int $error`  
  One of PHP's UPLOAD_ERR_* codes.
- `ok(): bool`
- `contents(): string`
- `moveTo(string $target): void`  
  Moves the file to $target, as move_uploaded_file() does; throws when it cannot.

### Cairo\Http\Response

`class Response`

- `__construct(public readonly int $status = 200, public readonly array $headers = [], public readonly string $body = '')`
- `static stream(callable $writer, int $status = 200, array $headers = []): self`  
  An answer whose body is sent while $writer runs: the client has the status and the headers first, then every Stream::write() as it is made, and the answer ends when $writer returns.
- `static file(string $path, array $headers = []): self`  
  An answer that is the file at $path, which Go sends in place of a body: with ranges and If-Modified-Since, and without holding a PHP thread. The file must be under a directory given to $http->sendfile(). The content type is the file name's, unless $headers has one.
- `static events(callable $source, array $headers = []): self`  
  A Server-Sent Events answer: $source sends events for as long as it runs, and a browser reads them with EventSource.
- `static eventsFrom(string|array $topics, array $headers = [], float $keepAlive = 15.0): self`  
  A Server-Sent Events answer that Go serves: the client gets what is published to $topics (Topic::publish()) for as long as it stays, and no PHP runs for it. The handler decides who may listen to what, returns this, and its fiber ends.
- `static websocket(callable $handler, array $origins = [], array $protocols = [], int $maxMessage = 65536, float $ping = 30.0): self`  
  A WebSocket: the connection becomes one, and $handler runs with it in the request's fiber until it returns, which closes the socket.
- `static text(string $body, int $status = 200): self`
- `static html(string $body, int $status = 200): self`
- `static json(mixed $data, int $status = 200): self`

### Cairo\Http\Stream

`class Stream`: The body of an answer that is sent while its handler runs (Response::stream()). The status and the headers are with the client before the first write().

- `write(string $bytes): void`  
  Sends $bytes. It returns at once while Go has room for them, and waits, its fiber only, behind a client that reads slowly. Pieces written together leave together.

### Cairo\Http\Events

`class Events`: The events of a Server-Sent Events answer (Response::events()), which a browser reads with EventSource.

- `send(string $data, ?string $event = null, ?string $id = null): void`  
  Sends one event. $event names it for addEventListener(); without a name it is a "message". The browser sends the last $id it saw as the Last-Event-ID header when it connects again.
- `comment(string $text = ''): void`  
  A line that the browser ignores: what keeps a proxy from closing a quiet stream.
- `retry(int $milliseconds): void`  
  Tells the browser how long to wait before it connects again.

### Cairo\Http\Message

`class Message`: One message of a WebSocket.

- `__construct(public readonly string $data, public readonly bool $binary = false)`

### Cairo\Http\WebSocket

`class WebSocket`: A WebSocket, in the fiber of the request that asked for it (Response::websocket()). The socket ends when its handler returns.

- `receive(): ?Message`  
  The next message of the client. It waits, its fiber only, until one arrives, and returns null once the client has closed or gone and all that it sent has been received.
- `send(string $data, bool $binary = false): void`  
  Sends a message: text, which must be UTF-8, or binary. It returns at once while Go has room for it, and waits, its fiber only, behind a client that reads slowly.
- `close(int $code = 1000, string $reason = ''): void`  
  Closes the socket with a status of your choosing, once what was sent is with the client. A handler that just returns closes it with 1000; statuses 3000 to 4999 are an app's own. receive() returns what the client had still sent, then null.
- `subscribe(string ...$topics): void`  
  The client gets what is published to these topics (Topic::publish()) as text messages, sent by Go: this fiber does not run for them.
- `unsubscribe(string ...$topics): void`  
  Ends that for these topics. A socket that ends leaves all of its topics.

### Cairo\Http\Topic

`class Topic`: Topics: a message is published once and Go sends it to every client that listens, the WebSockets that subscribed (WebSocket::subscribe()) and the Server-Sent Events answers of Response::eventsFrom(). The topics are this server process's, and nothing is kept: a client hears what is published while it listens.

- `static publish(string $topic, string $data, ?string $event = null, ?string $id = null): int`  
  Publishes $data to $topic and returns how many clients listen to it. It does not wait for them, and may be called from anywhere: a handler, a task, defer(). A WebSocket gets $data as a text message; a Server-Sent Events client gets an event with it, named $event when given, and with $id.

### Cairo\Http\Adapter

`class Adapter`: Runs framework code as Cairo handlers: PSR-15 request handlers (Slim, Mezzio, any PSR-15 stack) through PSR-7, and Symfony or Laravel kernels through HttpFoundation. Route handlers and $http->fallback() accept those objects directly; these methods are for doing it by hand.

- `static psr15(object $handler, ?object $factory = null): \Closure`  
  A Cairo handler running a PSR-15 handler. $factory makes the PSR-7 objects (a PSR-17 server request, stream and uploaded file factory in one); by default nyholm/psr7's or guzzlehttp/psr7's, whichever is installed.
- `static symfony(object $kernel, string $requestClass = 'Symfony\Component\HttpFoundation\Request'): \Closure`  
  A Cairo handler running a Symfony HttpKernelInterface, or a Laravel HTTP Kernel with $requestClass 'Illuminate\Http\Request'. terminate() runs after the response is sent.
- `static psr17(): object`  
  The PSR-17 factories of the PSR-7 implementation that is installed: nyholm/psr7, guzzlehttp/psr7, php-http/discovery's, laminas-diactoros (Mezzio) or slim/psr7.
- `static toPsr7(Request $req, object $factory): object`  
  A PSR-7 ServerRequestInterface for $req; route parameters become attributes.
- `static fromPsr7(object $response): Response`  
  A Cairo Response from a PSR-7 ResponseInterface. A body of unknown size, or a large one, is sent in pieces as it is read.
- `static toSymfony(Request $req, string $class = 'Symfony\Component\HttpFoundation\Request'): object`  
  A Symfony (or Laravel) Request for $req; route parameters become attributes. It is made as a front controller under PHP-FPM makes it (Request::createFromGlobals()): from what the superglobals would hold, by the factory the app set (Request::setFactory()) or the class's constructor. Not with Request::create(), which is for tests: it parses a URL made for it, builds the query string anew and gives the request headers its client did not send (User-Agent, Accept, Accept-Language, Accept-Charset).
- `static fromSymfony(object $response, ?object $request = null): Response`  
  A Cairo Response from a Symfony (or Laravel) Response. A streamed response, and a file that no X-Sendfile header leaves to the server, is sent right here, while its callback writes it: the Response that comes back then only stands for it.

### Cairo\Http\GoRoute

`class GoRoute`: The route is answered by the Go handler registered under $name with cairo.Route(), on Go's HTTP server: no PHP thread, no framework.

- `__construct(public readonly string $name)`

### Cairo\Http\RustRoute

`class RustRoute`: The route is answered by the Rust handler registered under $name with `route` in the cairo::module! of the binary's Rust library, as GoRoute is by a Go one.

- `__construct(public readonly string $name)`

## Cairo\Net

Functions:

- `function dial(string $network, string $address, array $options = []): Conn`  
  Connect to $address over Go's net package. $network: tcp, tcp4, tcp6, unix, udp, udp4, udp6, or tls (TCP + TLS client). In a request handler or async() task only the fiber waits.
- `function listen(string $network, string $address, array $options = []): Listener`  
  Listen for connections. $network: tcp, tcp4, tcp6, unix, or tls (pass cert, and key unless the cert file holds it). Port 0 picks a free one.
- `function listenPacket(string $network, string $address): PacketConn`  
  A datagram socket: udp, udp4, udp6 or unixgram.

### Cairo\Net\Conn

`class Conn`: A stream connection. Reads and writes wait for at most the timeout set with setTimeout() (none by default), and for the request's deadline. What a read had taken when that timeout ended it is the next read's.

- `__destruct()`
- `setTimeout(?float $seconds): static`  
  Timeout in seconds for each read and write; null or 0 for none.
- `read(int $max = 65536): string`  
  Up to $max bytes (16 MiB at most), as soon as any arrive; '' at end of stream (and, at once, for a $max of 0).
- `readExactly(int $length): string`  
  Exactly $length bytes (16 MiB at most), none being there at once; throws NetException (kind "eof") if the peer closes first.
- `readLine(string $eol = "\n", int $max = 65536): ?string`  
  Up to and including $eol (at most $max bytes); the rest of the stream if it ends first, or null at end of stream.
- `write(string $data): int`  
  Writes all of $data; returns its length.
- `closeWrite(): void`  
  Shut down the writing side: the peer reads end of stream.
- `close(): void`

### Cairo\Net\Listener

`class Listener`

- `__destruct()`
- `accept(?float $timeout = null): Conn`  
  The next connection; waits at most $timeout seconds (null: no limit), whatever other tasks wait here.
- `close(): void`

### Cairo\Net\PacketConn

`class PacketConn`

- `__destruct()`
- `readFrom(int $max = 65536, ?float $timeout = null): array`
- `writeTo(string $data, string $address, ?float $timeout = null): int`  
  Sends one datagram to $address: a host and a port, or the path of a unix socket. $timeout covers the lookup of a name, too.
- `close(): void`

### Cairo\Net\Resolver

`class Resolver`: DNS through Go's resolver. Pass a server ("1.1.1.1:53") to ask it instead of the system's resolver. Lookups of names that do not exist throw NetException with kind "not_found".

- `lookupHost(string $host): array`
- `lookupIPv4(string $host): array`
- `lookupIPv6(string $host): array`
- `lookupAddr(string $ip): array`
- `lookupCNAME(string $host): string`
- `lookupTXT(string $name): array`
- `lookupMX(string $name): array`
- `lookupNS(string $name): array`
- `lookupSRV(string $service, string $proto, string $name): array`  
  _$service._$proto.$name; with '' for both, $name is looked up as is.

### Cairo\Net\NetException

`class NetException extends \RuntimeException`

- `__construct(string $message, public readonly string $kind = 'io')`  
  $kind: dial, tls, listen, timeout, closed, eof, io, not_found or lookup

### Cairo\Net\TimeoutException

`class TimeoutException extends NetException`

## Cairo\Sync

### Cairo\Sync\WaitGroup

`class WaitGroup`: Waits for a set of tasks, as Go's sync.WaitGroup: go() starts a task that the group counts, and wait() returns when every counted task has ended. The tasks' results travel on a Channel.

- `go(callable $fn, mixed ...$args): void`  
  Start $fn(...$args) as a task that the group counts: add(1), Cairo\go() and done() when the task has ended, however it ended.
- `add(int $n = 1): void`  
  Count $n more tasks, for a task that calls done() itself. Call it before the task starts.
- `done(): void`  
  One counted task has ended.
- `wait(): void`  
  Wait until every counted task has ended. Only the fiber waits. Throws Context\DeadlineExceeded, Context\Canceled or Context\TaskFailed when the current context ends first, and after a task of the group failed also when no task is left to wait for.

### Cairo\Sync\Group

`class Group`: Tasks that succeed or fail together, as Go's errgroup.Group: the first exception that leaves one of its tasks cancels the others, and wait() throws it. The group takes the exceptions of its tasks: they end the group and not the request, so code that wants to go on after a failure runs its tasks in a group.

- `__construct()`
- `context(): Context`  
  The context the group's tasks run under: canceled at the first failure, and when wait() returns.
- `limit(int $n): static`  
  At most $n tasks of the group run at a time: go() waits for a place. Call it before the first go().
- `go(callable $fn, mixed ...$args): void`  
  Start $fn(...$args) as a task of the group, under the group's context. With a limit, waits for a place first, and throws when the current context ends before there is one.
- `wait(): void`  
  Wait until every task of the group has ended, then cancel the group's context. Throws the first exception that left a task. Only the fiber waits; throws the current context's exception when that ends first.

### Cairo\Sync\Mutex

`class Mutex`: A lock between the tasks of one PHP thread, as Go's sync.Mutex: one task has it at a time, and lock() waits for it, in the order the tasks came. Waiting suspends only the fiber, and ends with the context it waits under (Context\DeadlineExceeded or Context\Canceled is thrown, and the lock is not taken): `$ctx->withTimeout(0.2)->run(fn () => $mutex->lock())` gives up after 0.2 s.

- `lock(): void`  
  Take the lock: waits while another task has it.
- `tryLock(): bool`  
  Take the lock if it is free and nobody waits for it: false otherwise, without waiting.
- `unlock(): void`  
  Give the lock back; the task that waited longest has it next. Throws \LogicException when it is not locked.
- `with(callable $fn): mixed`  
  Call $fn with the lock taken and return what it returns; the lock goes back however $fn ended.
- `static named(string $name): self`  
  The mutex that every PHP thread of the server shares under $name: one task of one thread has it at a time.

### Cairo\Sync\Semaphore

`class Semaphore`: A counting semaphore between the tasks of one PHP thread, as Go's semaphore.Weighted: $permits tasks at a time, for a limit on what runs together.

- `acquire(int $permits = 1): void`  
  Take $permits: waits until that many are free and nobody waits ahead.
- `tryAcquire(int $permits = 1): bool`  
  Take $permits if they are free and nobody waits: false otherwise, without waiting.
- `release(int $permits = 1): void`  
  Give $permits back. Throws \LogicException for more than are held.
- `with(callable $fn, int $permits = 1): mixed`  
  Call $fn with $permits taken and return what it returns; they go back however $fn ended.
- `available(): int`  
  How many permits are free now.
- `__construct(int $permits)`
- `static named(string $name, int $permits): self`  
  The semaphore that every PHP thread of the server shares under $name: $permits tasks at a time on all threads together, for a limit of the whole server.

### Cairo\Sync\Cond

`class Cond`: A condition that tasks wait for, as Go's sync.Cond: wait() gives up the mutex and suspends the fiber until signal() or broadcast() wakes it, then takes the mutex again. What it waits for is checked in a loop, with the mutex held.

- `__construct(public readonly Mutex $mutex = new Mutex())`
- `wait(): void`  
  Unlock the mutex, wait for signal() or broadcast(), and lock it again. When the context ends first, its exception is thrown and the mutex is NOT held: wait inside `$cond->mutex->with()`, which unlocks only what is still locked.
- `signal(): void`  
  Wake the task that has waited longest, if any waits.
- `broadcast(): void`  
  Wake every task that waits.

### Cairo\Sync\Once

`class Once`: Runs a function once, as Go's sync.Once: the first do() calls its function, and every do() that comes while it runs waits for it and calls nothing.

- `__construct()`
- `static named(string $name): self`  
  The Once that every PHP thread of the server shares under $name: its function runs once for the whole server, on the first thread that comes, and the tasks of every thread wait for it meanwhile.
- `do(callable $fn): void`  
  Call $fn unless a do() of this Once has run its function already; waits for one that is running.
- `value(callable $fn): mixed`  
  What $fn returns, computed once: the first value() calls $fn and keeps its result, and every later one returns that result and calls nothing; one that comes while $fn runs waits for it.

### Cairo\Sync\Atomic

`class Atomic`: An integer, a float or a bool that every PHP thread of the server reads and writes, as Go's atomic.Int64 and atomic.Bool: a counter, a flag, a number that must not lose an update. The same name is the same value on every thread, and each call is one step: no other thread's call happens in the middle of it.

- `static named(string $name, int|float|bool|null $initial = null): self`  
  The value called $name. The first thread to ask for a name makes it, with $initial as its value (0 with none); after that $initial only says what the caller takes it to hold, and a value of another type than it holds is a \LogicException.
- `load(): int|float|bool`  
  The value now.
- `store(int|float|bool $value): void`  
  Set the value.
- `add(int|float $delta): int|float`  
  Add $delta, which may be negative: the new value. An int past the largest integer wraps around, as in Go. Not for a bool (\LogicException).
- `swap(int|float|bool $value): int|float|bool`  
  Set the value: the one before.
- `compareAndSwap(int|float|bool $old, int|float|bool $new): bool`  
  Set the value to $new if it is $old now: whether it was. A float is compared as it is stored, bit for bit: 0.0 is not -0.0.

### Cairo\Sync\Map

`class Map`: A map that every PHP thread of the server reads and writes, as Go's sync.Map: a cache that one thread fills for all, a registry, what is known of each user or key. The same name is the same map on every thread, and each call is one step.

- `static named(string $name): self`  
  The map called $name: the first thread to ask for a name makes it.
- `load(int|string $key, mixed $default = null): mixed`  
  The value of $key, or $default where the map has none.
- `store(int|string $key, mixed $value): void`  
  Set the value of $key.
- `loadOrStore(int|string $key, mixed $value, ?bool &$loaded = null): mixed`  
  The value of $key if the map has one, and otherwise $value, which is then stored: of the threads that call this at once for a new key, one stores and all get its value. $loaded says whether the value was there.
- `loadAndDelete(int|string $key, mixed $default = null): mixed`  
  Take $key out: its value, or $default where the map had none.
- `delete(int|string $key): void`  
  Take $key out.
- `swap(int|string $key, mixed $value, mixed $default = null): mixed`  
  Set the value of $key: the one before, or $default where the map had none.
- `compareAndSwap(int|string $key, mixed $old, mixed $new): bool`  
  Set the value of $key to $new if it is $old now: whether it was. A key with no value is never swapped.
- `compareAndDelete(int|string $key, mixed $old): bool`  
  Take $key out if its value is $old now: whether it was.
- `range(callable $each): void`  
  Call $each with every key and its value, until it returns false. It walks a copy of the map taken when the call began, all of it in this thread's memory: what other threads store meanwhile is not in it.
- `clear(): void`  
  Take every key out.
- `count(): int`  
  How many keys the map has.
