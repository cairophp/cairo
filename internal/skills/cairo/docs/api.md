# PHP API

Every class and function of Cairo's PHP API in v0.19.0, with the first
line of its documentation. The same text is in your IDE once
[the stubs](ide.md) are installed (`composer require --dev cairophp/stubs`),
with the examples and the exceptions each one throws. The pages of this
reference show them at work.

This page is generated from the stubs: `python3 site/api.py cairo.php v0.19.0 > api.md`.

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
- `function offload(OffloadTask|string|array $fn, mixed ...$args): mixed`  
  Run CPU-heavy work on the offload thread pool, so this request thread keeps serving other fibers. The calling fiber suspends until it is done.

### Cairo\App

`class App`

- `maxInFlight(int $n): static`  
  Backpressure: at most $n requests in flight per request thread (0, the default, means no cap). Further requests wait in Go, which costs a goroutine, not PHP memory, until one finishes or their context ends. Use it when each request holds a lot of memory.
- `newestFirstAfter(float $seconds): static`  
  Overload: which request goes next while more of them wait than the server can run. Requests wait for a PHP thread in isolated and classic mode, and for a place of maxInFlight() in fiber mode, and the one that has waited longest goes first. Once that one has waited $seconds (0.1 by default), the newest goes first instead, until the oldest is younger again: under overload the oldest is the one closest to its client's own timeout, and a server that serves them in order answers nobody in time. 0 keeps the order of arrival.
- `maxQueueWait(float $seconds): static`  
  Overload: a request that has waited $seconds for a PHP thread (isolated and classic mode) or for a place of maxInFlight() is not run. Its client gets a 503 with Retry-After, a gRPC call UNAVAILABLE, right then. 0, the default, lets it wait until its deadline, or until its client leaves.
- `maxRequests(int $n): static`  
  Replace a request thread with a fresh one after it has served $n requests (0, the default, never). The old thread finishes the requests it holds first, so none fail. Use it to bound slow leaks.
- `maxMemory(int|string $limit): static`  
  Replace a request thread with a fresh one once, after a request, its PHP memory use (memory_get_usage()) is at least $limit: bytes, or a string such as '256M' (0, the default, never).
- `timeSlice(float $seconds): static`  
  Time slices, in fiber mode: a request whose code has computed for $seconds without waiting (0.005 by default, 0.001 at least; a thread that waits for its CPU or sits in one call does not count as computing) gives way to the other requests of that thread, and goes on once they have had their turn, after $seconds at the latest. From then on, until it waits, its slices are a quarter of $seconds (0.001 at least): it has shown that it computes. Without them a request that computes for a second keeps every request that shares its thread waiting for that second. The code is not told: it goes on where it was, as after a wait. It gives way only where nothing but its own PHP code is under way, so not inside the comparison of a usort(), an autoloader, __get() or a file that include_once is running, not inside one long call of a C function, and not while an error handler that it set since its last wait is on; a slice that is over inside __get() or another call that PHP made by itself ends once that has returned (from PHP 8.4). Code that reads and then writes what the thread's requests share, and counts on no other request running in between, keeps its turn with Cairo\keepTurn(). 0 turns them off: a request then has its thread until it waits or ends. `cairo serve --time-slice` overrides it.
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
- `remaining(): float`  
  Seconds left before the deadline, or INF when there is none.
- `err(): ?Context\ContextException`  
  Why the context ended (it, or a context it derives from), or null while it is live.
- `value(string $key, mixed $default = null): mixed`  
  A value Go middleware attached to the request, such as 'request_id' from Middleware::requestId(). Values PHP code stores are read with Context::get().
- `withTimeout(float $seconds): self`  
  A child context that ends $seconds from now, or earlier if this one ends. Run code under it with run(): every Cairo call it makes (HTTP, gRPC, sockets, SQL, sleep, channels, async() tasks) ends with it.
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

`class Channel implements \IteratorAggregate, \Countable`: A channel between fibers of one PHP thread, as in Go: send() waits until a receiver takes the value (or, with a capacity, until there is room), recv() waits for a value. Waiting suspends only the fiber, and also ends when the request's context ends (Context\DeadlineExceeded or Context\Canceled is thrown). After close(), receivers drain what is buffered, then get Channel\Closed; send() throws Channel\Closed.

- `send(mixed $value): void`
- `recv(): mixed`  
  The next value; throws Channel\Closed once the channel is closed and drained.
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

## Global functions

Functions:

- `function mercure_publish(string|array $topics, string $data = '', bool $private = false, ?string $id = null, ?string $type = null, ?int $retry = null): string`  
  Publish an update to the Mercure hub of this process ($http->mercure()), without HTTP and without a token. Only the calling fiber waits, for as long as the hub takes to hand the update to its subscribers' queues; it does not wait for the clients.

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

## Cairo\Grpc

### Cairo\Grpc\Server

`class Server`

- `use(\Cairo\Middleware $middleware): static`  
  Add Go-side middleware: requestId(), accessLog(), timeout(); see Cairo\Middleware.
- `proto(string $file): static`  
  A .proto file defining the services. Go compiles it at startup.
- `service(string $name, object|string $handler): static`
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

- `recv(): array|object|null`
- `send(array|object $message): void`
- `getIterator(): \Generator`

### Cairo\Grpc\Client

`class Client`: A gRPC client over grpc-go, for unary calls. Messages are protojson arrays (or generated message objects); Go encodes them with the descriptors of the given .proto files. `cairo gen` also writes a typed client per service (GreeterClient) that carries its descriptors.

- `call(string $method, array|object $request, array $options = []): array`  
  Calls a unary method and returns the reply as a protojson array. A status other than OK throws Cairo\Grpc\ClientException with its code.
- `invoke(string $method, array|object $request, array $options = []): Reply`  
  Like call(), with the reply's headers and trailers.
- `stream(string $method, array $options = [], ?string $class = null): ClientStream`  
  Opens a streaming call (client-streaming or bidirectional). $class is the generated reply class recv() builds, or null for arrays.
- `serverStream(string $method, array|object $request, array $options = [], ?string $class = null): ClientStream`  
  Starts a server-streaming call with its one request; read the replies with recv() or foreach.

### Cairo\Grpc\ClientStream

`class ClientStream implements \IteratorAggregate`: A streaming call made with Client::stream() or serverStream(), or a generated client's streaming method. send() and closeSend() for the requests, recv() for the replies (null at the end; a failed call throws Cairo\Grpc\ClientException). Iterating reads the replies. Generated clients type it as ClientStream<Request, Reply>.

- `__destruct()`
- `send(array|object $message): void`
- `closeSend(): void`  
  No more requests: the server sees the end of the client's stream. Returns once the requests that were sent are written.
- `recv(): array|object|null`
- `closeAndRecv(): array|object`  
  For client-streaming methods: end the requests and read the one reply.
- `close(): void`  
  Cancels the call if it is still running.
- `headers(): array`
- `trailers(): array`
- `getIterator(): \Generator`

### Cairo\Grpc\Reply

`class Reply`

- `__construct(public readonly array $message, public readonly array $headers, public readonly array $trailers)`

## Cairo\Http

### Cairo\Http\Server

`class Server`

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
  Serve the PHP scripts under $dir as a web server in front of PHP-FPM does, for apps that are a set of scripts (WordPress): /a/b.php runs b.php, /x.php/more runs x.php with PATH_INFO /more, a directory runs its index.php, and a path that names nothing runs $front, the front controller ($dir/index.php by default). The other files under $dir are served by Go, as publicDir() serves them; the source of a script never is, nor hidden files. Needs App::concurrency('classic'): each request has a PHP request of its own. The script sees the superglobals, php://input, echo and header() as under PHP-FPM.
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
- `mercure(): Mercure`  
  Serve a Mercure hub at /.well-known/mercure and return its settings: see Mercure. A process has one hub.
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
  Moves the file to $target; throws when it cannot.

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

### Cairo\Http\Mercure

`class Mercure`: The Mercure hub of an HTTP server, at /.well-known/mercure: browsers subscribe to topics with an EventSource, and what is published to a topic goes to all of its subscribers. PHP publishes with mercure_publish(); other programs publish with a POST and a token. Go serves every subscriber: no PHP thread and no fiber is held.

- `issuer(string $identifier, string $publisher = '', string $subscriber = '', string $algorithm = 'HS256'): static`  
  Trust the tokens of one issuer: $identifier is their `iss` claim. $publisher verifies the token of a program that publishes with a POST, $subscriber the token of a client that subscribes to private updates; leave one empty and the hub takes no token of that role. A key is a secret for the HS algorithms, or a public key in PEM for the others (RS256, ES256, EdDSA and their kin). Read keys from the environment, never from the code.
- `anonymous(): static`  
  Let clients without a token subscribe. They get the updates that are not private.
- `cors(array $origins): static`  
  The sites whose pages may subscribe from a browser (CORS), as origins: 'https://app.example.com', or '*' for any. Pages of the hub's own origin need none.
- `publishOrigins(array $origins): static`  
  The sites whose pages may publish with the token cookie. A program that sends its token in the Authorization header needs none.
- `history(string $file, int $size = 0): static`  
  Keep the updates in $file, so that a client which comes back with its last event id gets what it missed, also after a restart. $size is how many updates are kept, 0 for all of them. Without this call nothing is kept: a client gets what is published while it listens.
- `subscriptions(): static`  
  Turn on the subscription API and the events that tell who subscribes to what.
- `compatibility(int $version = 8): static`  
  Also take the clients and tokens of the protocol before Mercure 1.0 (`?topic=`, the `mercure` claim), for the time it takes to move them: $version is 8, or 7 for the oldest. It relaxes how tokens are checked, so turn it off again when the clients moved.
- `resource(string $identifier): static`  
  The audience (`aud`) that tokens must name, as an absolute URL. Without it, it is the hub's URL as the client asked for it, which is not the public one behind a proxy that ends TLS: say it there ('https://example.com/.well-known/mercure').
- `publicUrls(array $urls): static`  
  Answer only for these public URLs of the server (scheme and host); a request for another host gets 421.
- `timeouts(float $heartbeat = 40.0, float $write = 600.0, float $dispatch = 5.0): static`  
  Seconds. $heartbeat: a comment goes to a quiet subscriber that often, so that no proxy closes its connection. $write: a subscriber is closed after that long, and connects again. $dispatch: how long one update may take to reach a subscriber before the subscriber is dropped. 0 turns the first two off.
- `const SUBSCRIPTIONS = 10000`  
  How many subscriptions a hub holds at once unless limits() says otherwise.
- `limits(int $total = self::SUBSCRIPTIONS, int $perToken = 0, int $perClient = 0): static`  
  How many subscriptions may be open at once: in all, with one token, and from one client address. 0 is no limit. A hub has a limit in all from the start, because a subscription costs its client nothing and the server memory. It has none for a client's address: behind a proxy every client has the proxy's.
- `cookie(string $name): static`  
  The name of the cookie a browser sends its token in. The default, `__Secure-mercure_access_token`, only travels over HTTPS: give a name without that prefix for development over plain HTTP.
- `debugger(): static`  
  Serve the hub's debugging page at /.well-known/mercure/debug/. Not for production.

## Cairo\Net

Functions:

- `function dial(string $network, string $address, array $options = []): Conn`  
  Connect to $address over Go's net package. $network: tcp, tcp4, tcp6, unix, udp, udp4, udp6, or tls (TCP + TLS client). In a request handler or async() task only the fiber waits.
- `function listen(string $network, string $address, array $options = []): Listener`  
  Listen for connections. $network: tcp, tcp4, tcp6, unix, or tls (pass cert, and key unless the cert file holds it). Port 0 picks a free one.
- `function listenPacket(string $network, string $address): PacketConn`  
  A datagram socket: udp, udp4, udp6 or unixgram.

### Cairo\Net\Conn

`class Conn`: A stream connection. Reads and writes wait for at most the timeout set with setTimeout() (none by default), and for the request's deadline.

- `__destruct()`
- `setTimeout(?float $seconds): static`  
  Timeout in seconds for each read and write; null or 0 for none.
- `read(int $max = 65536): string`  
  Up to $max bytes (16 MiB at most), as soon as any arrive; '' at end of stream.
- `readExactly(int $length): string`  
  Exactly $length bytes (16 MiB at most); throws NetException (kind "eof") if the peer closes first.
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
  The next connection; waits at most $timeout seconds (null: no limit).
- `close(): void`

### Cairo\Net\PacketConn

`class PacketConn`

- `__destruct()`
- `readFrom(int $max = 65536, ?float $timeout = null): array`
- `writeTo(string $data, string $address, ?float $timeout = null): int`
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
