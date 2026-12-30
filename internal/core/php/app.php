<?php
/**
 * Cairo\App: what server.php returns. It declares the PHP threads, the
 * concurrency mode, the limits and the servers; Go reads it once, at boot.
 */

declare(strict_types=1);

namespace Cairo {

    #[\Cairo\Internal\Copied]
    final class App
    {
        use AppLimits;
        use AppServers;
        use Configured;

        /** What cairo.yml may set of an App (config.File.Declaration in Go). */
        private const CONFIGURABLE = ['threads', 'offloadThreads', 'concurrency', 'maxInFlight', 'maxRunning', 'newestFirstAfter', 'maxQueueWait', 'maxRequests', 'maxMemory', 'maxTotalMemory', 'timeSlice', 'sharedLimits', 'hooks', 'nonBlocking', 'blocking', 'slowRequests', 'heavyRoutes', 'detectBlocking', 'detectLeaks', 'detectRaces', 'tracing'];

        private int $threads = 0;
        private int $offloadThreads = 0;
        private float $detectBlocking = 0.0;
        private float $slowRequests = 0.0;
        private float $heavyRoutes = 0.0;
        /** @var array{on: bool, service: string, endpoint: string, sample: ?float} */
        private array $tracing = ['on' => false, 'service' => '', 'endpoint' => '', 'sample' => null];
        private bool $detectLeaks = false;
        /** @var list<string> "Class::$property" the leak detector skips */
        private array $leaksIgnored = [];
        /** @var array{on: bool, ignore: list<string>} */
        private array $detectRaces = ['on' => false, 'ignore' => []];
        private int $hooks = Hook::ALL;
        /** @var array<string, int> App::nonBlocking()'s entries => fibers of a thread inside at once (1: turns, 0: any number, -1: one on each connection) */
        private array $nonBlocking = [];
        /** @var array<string, true> App::blocking()'s entries: on no list, whoever put them there */
        private array $blocking = [];
        private string $concurrency = 'fibers';
        /** @var list<object|callable> */
        private array $resets = [];
        /** @var list<mixed> handler id => handler */
        private array $handlers = [];
        /** @var list<string> handler id => route ("GET /users/{id}", "helloworld.Greeter") */
        private array $routes = [];
        /** @var array<string, int> handle()'s names => handler id */
        private array $named = [];

        /** An App starts from what cairo.yml sets, when the server has one. */
        public function __construct()
        {
            if (Internal\Runtime::$config !== null) {
                $this->startFrom(Internal\Runtime::$config);
            }
        }

        /**
         * Number of PHP threads: 'auto' or a number. 'auto', the default,
         * is one for each CPU the process may use: the machine's CPUs, or
         * in a container with a CPU limit the limit, rounded up (2 at
         * least). Each thread boots the app, so name a number where memory
         * is the limit.
         */
        public function threads(int|string $threads): static
        {
            $this->own(__FUNCTION__);
            $this->threads = self::count($threads);
            return $this;
        }

        /**
         * Number of PHP threads for Cairo\offload() jobs: 'auto' (one for
         * each CPU the process may use, as threads() counts them) or a
         * number. With 'auto', the default, an offload thread runs
         * server.php when its first job comes, so an app that never calls
         * offload() does not boot on them. Name a number and they run it as
         * the server starts, as the request threads do.
         */
        public function offloadThreads(int|string $threads): static
        {
            $this->own(__FUNCTION__);
            $this->offloadThreads = self::count($threads);
            return $this;
        }

        private static function count(int|string $threads): int
        {
            if ($threads === 'auto') {
                return 0;
            }
            if (is_int($threads) && $threads > 0) {
                return $threads;
            }
            throw new \InvalidArgumentException("threads must be 'auto' or a positive integer");
        }

        /**
         * 'fibers' (the default): each PHP thread runs many requests at once.
         * 'isolated': each thread runs one request at a time, for apps that keep
         * request state in globals or singletons. Isolated requests also get
         * $_GET, $_POST, $_COOKIE, $_SERVER and $_REQUEST, and may echo their
         * output and call header() instead of returning a Response.
         * 'classic': isolated, and each request also has a PHP request of its
         * own, as under PHP-FPM: what a request defines (functions, classes,
         * constants, globals, included files) is gone for the next one. For
         * apps that are a set of scripts, such as WordPress (see
         * Http\Server::scripts()).
         */
        public function concurrency(string $mode): static
        {
            if ($mode !== 'fibers' && $mode !== 'isolated' && $mode !== 'classic') {
                throw new \InvalidArgumentException("concurrency must be 'fibers', 'isolated' or 'classic'");
            }
            if ($mode !== $this->concurrency) {   // an app that says which mode it needs can be started in that mode
                $this->own(__FUNCTION__);
            }
            $this->concurrency = $mode;
            return $this;
        }

        /** @internal Isolated or classic: a thread runs one request at a time. */
        public function isolated(): bool
        {
            return $this->concurrency !== 'fibers';
        }

        /** @internal */
        public function classic(): bool
        {
            return $this->concurrency === 'classic';
        }

        private bool $entry = false;

        /**
         * @internal The request threads call cairo serve's entry function in
         * place of running the server file, which made this App
         * (core.Options.Entry): a folder or a plain script served with no
         * declaration.
         */
        public function servedByEntry(): static
        {
            $this->entry = true;
            return $this;
        }

        /**
         * Declares this app's servers and serves them on this PHP thread,
         * returning when the thread is told to stop. For a framework's
         * runner, called from the file that cairo serve runs, which then
         * never returns an App (cairophp/symfony-runtime: Symfony's front
         * controller ends the script with exit(0) once the runner returns).
         * A server.php that returns its App does not call it.
         */
        public function serve(): void
        {
            \Cairo\Internal\serve($this);
        }

        /**
         * Development aid: log, with its stack, any request that keeps its
         * PHP thread busy for more than $seconds without waiting on Cairo (a
         * CPU loop, or a blocking call Cairo does not hook), since every other
         * request on that thread waits meanwhile. 0 (the default) turns it off.
         * Isolated mode, where blocking is expected, is not reported.
         */
        public function detectBlocking(float $seconds = 0.1): static
        {
            $this->own(__FUNCTION__);
            if ($seconds < 0 || !\is_finite($seconds)) {
                throw new \InvalidArgumentException('detectBlocking must be a number of seconds, 0 or more');
            }
            $this->detectBlocking = $seconds;
            return $this;
        }

        /**
         * Development aid: log the static properties that hold request state
         * but are not request-local (see Cairo\RequestLocal), so one request
         * could read another's value:
         *
         *     level=WARN msg="static changed by a request" route="GET /orders" static=App\Tenant::$current
         *
         * When a request ends, every static property of the app's classes is
         * compared with its value at the previous request's end, a few
         * levels into arrays and objects. A static that is set once and then
         * kept (a lazy cache) is not reported; one that changes again on a
         * later request is. Registered statics and Cairo's own are skipped,
         * and so are those in $ignore: caches that grow but hold no request's
         * state, such as 'Illuminate\Support\Str::$snakeCache'. Each static
         * is logged at most once a minute. Keep it off in production: it
         * reads every static on every request, about 3 ms on a Laravel app.
         *
         * @param list<string> $ignore "Class::$property"
         */
        public function detectLeaks(bool $on = true, array $ignore = []): static
        {
            $this->own(__FUNCTION__);
            $this->detectLeaks = $on;
            $this->leaksIgnored = $ignore;
            return $this;
        }

        /**
         * Development aid: watch the properties that the tasks of a thread
         * share, static ones and those of an object that more than one task
         * uses, and log the ones that they race for, with the three lines of
         * code that make the race:
         *
         *     level=WARN msg="race (stale write)" property=App\Stock::$left read=/app/Cart.php:44 changed=/app/Cart.php:46 written=/app/Cart.php:46
         *
         * A stale write is a value made of one that another task changed
         * meanwhile: the other change is lost. The other report is of a value
         * that one request gave a property, another request changed, and the
         * first one used. Each property is logged once, and a server that
         * found one exits with status 66 when it stops, so a test run against
         * it fails. The properties in $ignore ('App\Stock::$left') are left
         * out.
         *
         * It is for development and tests: PHP's JIT is off with it. `cairo
         * serve --race`, CAIRO_RACE=on and cairo.yml's diagnostics.detect_races
         * turn it on without a line of code, and --race=false turns it off.
         *
         * @param list<string> $ignore "Class::$property"
         */
        public function detectRaces(bool $on = true, array $ignore = []): static
        {
            $this->own(__FUNCTION__);
            $this->detectRaces = ['on' => $on, 'ignore' => $ignore];
            return $this;
        }

        /**
         * @internal
         * @return ?list<string> the statics to skip, or null when the detector is off
         */
        public function leaksIgnored(): ?array
        {
            return $this->detectLeaks ? $this->leaksIgnored : null;
        }

        /**
         * Log every request that takes longer than $seconds, with where its
         * time went, measured in Go with no code in the app:
         *
         *     slow request route="GET /orders/{id}" ms=1240 php_ms=40 longest_run_ms=12 socket="38 in 310ms" http="2 in 890ms"
         *
         * Kinds: http (curl),
         * socket (hooked sockets: PDO pgsql and MySQL, Redis, streams), connect
         * (DNS, connect, TLS), sleep, wait (channels, select(), Cairo\Pool
         * with acquireTimeout), offload and grpc. Waits of async() tasks run side by side, so the kinds can
         * add up to more than the request. php_ms is the time when none of
         * the request's fibers was waiting in Go: running PHP, or queued
         * behind other requests on its thread. longest_run_ms is the longest
         * stretch of PHP it ran without yielding, while every other request on
         * its thread waited: move the work to offload() when it is high. 0
         * (the default) turns it off.
         */
        public function slowRequests(float $seconds = 1.0): static
        {
            $this->own(__FUNCTION__);
            if ($seconds < 0 || !\is_finite($seconds)) {
                throw new \InvalidArgumentException('slowRequests must be a number of seconds, 0 or more');
            }
            $this->slowRequests = $seconds;
            return $this;
        }

        /**
         * Log a warning for each route that runs PHP for longer than $seconds
         * without yielding (a CPU loop, a big json_encode, image work), since
         * every other request on its thread waits meanwhile:
         *
         *     level=WARN msg="heavy route: move its CPU work to offload()" route="POST /report" longest_run_ms=212
         *
         * Move that work to Cairo\offload(), which runs it on another thread.
         * Measured in Go with no code in the app, like slowRequests(), and
         * logged at most once a minute per route. Isolated mode, where
         * blocking calls are expected and would count as PHP, is not
         * reported. 0 (the default) turns it off.
         */
        public function heavyRoutes(float $seconds = 0.05): static
        {
            $this->own(__FUNCTION__);
            if ($seconds < 0 || !\is_finite($seconds)) {
                throw new \InvalidArgumentException('heavyRoutes must be a number of seconds, 0 or more');
            }
            $this->heavyRoutes = $seconds;
            return $this;
        }

        /**
         * Trace every request and gRPC call with OpenTelemetry and send the
         * spans to a collector with OTLP over HTTP. A request that arrives
         * with a W3C traceparent header continues that trace. PHP gets the
         * request's span as $ctx->value('traceparent') in its handler, and
         * as the traceparent header of an HTTP request, to pass on in its
         * own calls or to continue with an OpenTelemetry SDK of its own;
         * calls through Cairo\Grpc\Client carry it by themselves.
         *
         * What is null here comes from the standard variables of the
         * environment: OTEL_SERVICE_NAME, OTEL_EXPORTER_OTLP_ENDPOINT
         * (http://localhost:4318 for a collector on the same machine) and
         * OTEL_TRACES_SAMPLER. So do the exporter's headers, timeouts and
         * certificates (OTEL_EXPORTER_OTLP_HEADERS and the like): keep
         * tokens there, not in this file.
         *
         * @param ?string $service  the service's name in its traces
         * @param ?string $endpoint the collector's address, as OTEL_EXPORTER_OTLP_ENDPOINT has it
         * @param ?float  $sample   the share of traces that start here to record, 0 to 1
         */
        public function tracing(?string $service = null, ?string $endpoint = null, ?float $sample = null): static
        {
            $this->own(__FUNCTION__);
            if ($sample !== null && ($sample < 0 || $sample > 1 || \is_nan($sample))) {
                throw new \InvalidArgumentException('tracing: sample must be between 0 and 1');
            }
            $this->tracing = ['on' => true, 'service' => $service ?? '', 'endpoint' => $endpoint ?? '', 'sample' => $sample];
            return $this;
        }

        /**
         * Things to reset after every request in isolated mode: objects with a
         * reset() method (Cairo\Resettable, Symfony's ResetInterface) or
         * callables. Use it for services that keep per-request state.
         */
        public function resetAfterRequest(object|callable ...$things): static
        {
            foreach ($things as $thing) {
                $this->resets[] = $thing;
            }
            return $this;
        }

        /** @internal */
        public function runResets(): void
        {
            foreach ($this->resets as $thing) {
                try {
                    if (is_object($thing) && !$thing instanceof \Closure && method_exists($thing, 'reset')) {
                        $thing->reset();
                    } else {
                        $thing();
                    }
                } catch (\Throwable $e) {
                    \cairo_log('cairo: reset after request failed: ' . $e);
                }
            }
        }

        /**
         * Which blocking PHP functions suspend the fiber instead of blocking
         * the thread: Hook::ALL (the default), Hook::NONE, or Hook::* flags.
         */
        public function hooks(int $flags): static
        {
            $this->own(__FUNCTION__);
            $this->hooks = $flags;
            return $this;
        }

        /** @internal */
        public function hookFlags(): int
        {
            return $this->hooks;
        }

        /**
         * Make the waits of more extensions suspend the fiber instead of
         * blocking the thread: their poll(), select(), recv(), read(),
         * connect() and waitpid() calls, file locks and syncs. An entry is
         * an extension's name ("memcached"), one of its functions
         * ("sockets:socket_read", "redis:Redis::get") or a PDO driver
         * ("pdo:sqlite").
         *
         * The fibers of a thread take turns in such an extension: while one
         * waits inside it, another that calls it waits for the first to
         * come out, and every other fiber runs. That needs no knowledge of
         * the extension. With $concurrent, fibers are inside it at the same
         * time, each on a connection of its own: at your own risk, an
         * extension that holds a lock while it waits freezes the thread
         * when a second fiber enters it.
         *
         * With $max as well, at most that many fibers of a thread are
         * inside at the same time and the next one waits for a place, for
         * a library that takes only so many calls of a thread at once.
         * Oracle's client is one: "pdo:oci" has a limit of 16 unless you
         * name another.
         *
         * With $perConnection, the fibers take turns on each connection
         * instead of in the whole extension: a call waits only for the
         * fiber that is inside a call on the same object (a method's, or
         * the first argument of a function; a PDO statement's connection),
         * so fibers on connections of their own wait at the same time and
         * a connection that fibers share still answers each its own. An
         * object that shares a connection is tied to it: what a call on a
         * connection returns (a statement, a result), what is constructed
         * from one of its objects (a channel, a queue), and the Memcached
         * objects of one persistent id and MongoDB Managers of one URI.
         * An extension that keeps something for the whole thread, or
         * shares a connection in a way no call shows, takes turns.
         *
         * A function that an entry names follows that entry and not its
         * extension's, whichever was listed first: an extension can take
         * turns while one function of it is concurrent.
         *
         * The extensions that are known to hold the thread need no line
         * here: one that is loaded is listed at the level it was measured
         * right at (Hook::LOADED). With $perConnection: sockets, ftp, ldap,
         * gearman, http, memcached, mongodb, ssh2, sqlsrv, odbc, amqp and
         * PDO's dblib, odbc, sqlsrv and firebird drivers. Taking turns:
         * imap, oci8, PDO's oci driver, snmp, grpc, smbclient and gnupg.
         * SQLite, through PDO or sqlite3, is listed for its waits for a
         * lock, and reads, writes and syncs its file on the thread. A line
         * here gives one of them the level you name, and blocking() takes
         * it off the list.
         *
         * @param list<string> $extensions
         * @param int $max fibers of a thread inside at once, 1 to 64; 0: any number
         */
        public function nonBlocking(array $extensions, bool $concurrent = false, int $max = 0, bool $perConnection = false): static
        {
            $this->own(__FUNCTION__);
            if ($max < 0 || $max > 64 || ($max !== 0 && !$concurrent)) {
                throw new \InvalidArgumentException('nonBlocking(): max is 1 to 64, with concurrent: true');
            }
            if ($perConnection && $concurrent) {
                throw new \InvalidArgumentException('nonBlocking(): perConnection and concurrent are two levels, name one');
            }
            foreach ($extensions as $name) {
                $this->nonBlocking[self::entry('nonBlocking', $name)] = $perConnection ? -1 : ($concurrent ? $max : 1);
            }
            return $this;
        }

        /**
         * Leave the waits of these extensions to block the thread, as
         * PHP's own do: each entry (named as for nonBlocking()) is on no
         * list, neither the one of loaded extensions nor Cairo's own nor
         * nonBlocking()'s. For a library that misbehaves when its waits
         * suspend the fiber. Hook::LOADED turns the whole list of loaded
         * extensions off: hooks(Hook::ALL & ~Hook::LOADED).
         *
         * @param list<string> $extensions
         */
        public function blocking(array $extensions): static
        {
            $this->own(__FUNCTION__);
            foreach ($extensions as $name) {
                $this->blocking[self::entry('blocking', $name)] = true;
            }
            return $this;
        }

        /** The name of an entry of nonBlocking() or blocking(), as the list has it. */
        private static function entry(string $method, mixed $name): string
        {
            if (!\is_string($name) || \preg_match('/^[A-Za-z0-9_]{1,63}(:[A-Za-z0-9_\\\\]{1,60}(::[A-Za-z0-9_]{1,30})?)?$/D', $name) !== 1) {
                throw new \InvalidArgumentException($method . '(): not an extension name: ' . \var_export($name, true));
            }
            return \strtolower($name);
        }

        /**
         * @internal
         * @return array<string, int> name => fibers of a thread inside it at once (1: turns, 0: any number, -1: one on each connection)
         */
        public function nonBlockingList(): array
        {
            return $this->nonBlocking;
        }

        /**
         * @internal
         * @return array<string, true>
         */
        public function blockingList(): array
        {
            return $this->blocking;
        }

        /** @internal The threshold of detectBlocking() in seconds, 0: off. */
        public function blockingAfter(): float
        {
            return $this->detectBlocking;
        }

        /**
         * Declares a handler that the app's Go code calls by name, with
         * cairo.Call(ctx, 'orders.paid', $in, &$out): a consumer of a queue
         * or a timer that Go runs (cairo.OnStart) and whose work is PHP's.
         *
         *     $app->handle('orders.paid', function (array $order, Context $ctx): array {
         *         return ['ok' => $orders->markPaid((int) $order['id'])];
         *     });
         *
         * $handler is fn (array $args, Context $ctx): mixed. A call runs as
         * a request does: in a fiber of its own, under a context that ends
         * with the caller's, and it counts against maxInFlight(). What it
         * returns goes back to Go as a copy. An exception fails the call:
         * a Cairo\NativeException with its kind, anything else as "php"
         * with its message, and its trace in the log.
         *
         * A name is lowercase words of letters, digits and underscores
         * joined by dots, 64 bytes at most. Go reaches the handlers
         * declared here and nothing else of the app's PHP.
         *
         * @param callable(array<mixed>, Context): mixed $handler
         */
        public function handle(string $name, callable $handler): static
        {
            if (strlen($name) > 64 || preg_match('/^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$/D', $name) !== 1) {
                throw new \InvalidArgumentException("handle(): '$name' is not a handler's name: lowercase words joined by dots, 64 bytes at most");
            }
            if (isset($this->named[$name])) {
                throw new \LogicException("handle(): the handler $name is declared twice");
            }
            $this->named[$name] = $this->register($handler, 'handler:' . $name);
            return $this;
        }

        /** @internal */
        public function register(mixed $handler, string $route = ''): int
        {
            Internal\Main::open($this);
            $this->handlers[] = $handler;
            $this->routes[] = $route;
            return count($this->handlers) - 1;
        }

        /**
         * @internal Only HTTP servers whose routes are all scripts(): what a
         * request runs is the script Go names, whatever the handler ids are.
         */
        public function scriptsOnly(): bool
        {
            if ($this->named !== []) {
                return false;   // a handler call is no script: the scheduler answers it
            }
            foreach ($this->servers as $servers) {
                foreach ($servers as $server) {
                    if (!$server instanceof Http\Server || !$server->scriptsOnly()) {
                        return false;
                    }
                }
            }
            return array_filter($this->servers) !== [];
        }

        /** @internal the route of handler $id, as logs name it */
        public function routeName(int $id): string
        {
            return $this->routes[$id] ?? '';
        }

        /** @internal */
        public function handler(int $id): mixed
        {
            return $this->handlers[$id] ?? throw new \LogicException("unknown handler id $id");
        }

        /** @internal */
        public function spec(): array
        {
            // Go's core reads the settings; what an extension declared goes
            // under its name, for the extension's Go half to read.
            $spec = ['threads' => $this->threads, 'offload_threads' => $this->offloadThreads, 'max_in_flight' => $this->maxInFlight, 'max_running' => $this->isolated() && !$this->classic() ? $this->maxRunning : 0, 'max_total_memory' => $this->maxTotalMemory, 'newest_first_after' => $this->newestFirstAfter, 'max_queue_wait' => $this->maxQueueWait, 'isolated' => $this->isolated(), 'classic' => $this->classic(), 'scripts_only' => $this->classic() && $this->scriptsOnly(), 'entry' => $this->entry, 'shared' => $this->sharedLimits, 'extensions' => []];
            foreach ($this->servers as $extension => $servers) {
                $spec['extensions'][$extension] = array_map(static fn (Http\Server|Grpc\Server $server): array => $server->spec(), $servers);
            }
            $spec['extensions']['timing'] = ['slow_requests' => $this->slowRequests, 'heavy_routes' => $this->isolated() ? 0.0 : $this->heavyRoutes];
            $spec['extensions']['blocking'] = ['after' => $this->detectBlocking];
            $spec['extensions']['races'] = $this->detectRaces;
            $spec['extensions']['slices'] = ['seconds' => $this->timeSlice];
            $spec['extensions']['tracing'] = $this->tracing;
            if ($this->named !== []) {
                $spec['extensions']['handlers'] = $this->named;
            }
            return $spec;
        }
    }

    /** A service that keeps per-request state; see App::resetAfterRequest(). */
    interface Resettable
    {
        public function reset(): void;
    }
}
