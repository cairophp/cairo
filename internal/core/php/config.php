<?php
/**
 * The settings of a program (`cairo run`) that are its process's: threads,
 * limits, and what watches the requests. What one server has (its address,
 * TLS, routes) is set on the server. cairo.yml sets the same ones.
 */

declare(strict_types=1);

namespace Cairo {

    use Cairo\Internal\Main;

    /**
     * The settings of the whole program:
     *
     *     Config::threads(8);
     *     Config::maxMemory('256M');
     *
     *     $api = new Http\Server(':8080');
     *     $api->serve();
     *
     * Call them before the first serve(): the PHP threads that answer the
     * requests start with what is set by then, and a later call throws.
     * cairo.yml sets the same ones without code; a setting that is in both
     * is an error that names both places. The program's own tasks have
     * hooks(), nonBlocking(), blocking(), detectBlocking() and timeSlice()
     * from the call on, whether a server follows or not.
     */
    final class Config
    {
        private function __construct()
        {
        }

        /**
         * PHP threads that run requests: 'auto' (the default) or a number.
         * 'auto' is one for each CPU the process may use, CPU affinity and
         * a container's limit counted. With 1 in fiber mode the requests
         * run on the program's own thread and share its variables; with
         * more, each thread has a copy of what the handlers use. `cairo run
         * --threads` overrides it.
         */
        public static function threads(int|string $threads): void
        {
            self::app(__FUNCTION__)?->threads($threads);
        }

        /**
         * PHP threads for Cairo\offload() jobs: 'auto' (the default, one for
         * each CPU, each started by its first job) or a number, which start
         * with the servers.
         */
        public static function offloadThreads(int|string $threads): void
        {
            self::app(__FUNCTION__)?->offloadThreads($threads);
        }

        /**
         * How a PHP thread runs requests. 'fibers' (the default): many at
         * once. 'isolated': one at a time, for code that keeps a request's
         * state in globals or singletons; it also has $_GET, $_POST,
         * $_COOKIE and $_SERVER, and may echo and call header(). 'classic':
         * isolated, and what a request defines (functions, classes,
         * constants, globals) is gone for the next one, as under PHP-FPM.
         * The program's own tasks run side by side in every mode.
         *
         * @param 'fibers'|'isolated'|'classic' $mode
         */
        public static function concurrency(string $mode): void
        {
            self::app(__FUNCTION__)?->concurrency($mode);
        }

        /**
         * At most $requests requests in flight for each request thread (0,
         * the default: no cap). The others wait in Go, which costs no PHP
         * memory. For requests that each hold a lot of memory.
         */
        public static function maxInFlight(int $requests): void
        {
            self::app(__FUNCTION__)?->maxInFlight($requests);
        }

        /**
         * Isolated mode with more threads than CPUs: at most $threads of
         * them run a request at a time (0, the default: all). A thread that
         * waits with its request gives its place to another request. About
         * the number of CPUs is a good value.
         */
        public static function maxRunning(int $threads): void
        {
            self::app(__FUNCTION__)?->maxRunning($threads);
        }

        /**
         * Overload: requests that wait for a thread or for a place of
         * maxInFlight() go oldest first until the oldest has waited $seconds
         * (0.1 by default), and newest first from then on, because the
         * oldest is the one whose client gives up first. 0 keeps the order
         * of arrival.
         */
        public static function newestFirstAfter(float $seconds): void
        {
            self::app(__FUNCTION__)?->newestFirstAfter($seconds);
        }

        /**
         * Overload: a request that has waited $seconds for a thread or a
         * place is not run. Its client gets a 503 with Retry-After, a gRPC
         * call UNAVAILABLE. 0 (the default): it waits until its deadline.
         */
        public static function maxQueueWait(float $seconds): void
        {
            self::app(__FUNCTION__)?->maxQueueWait($seconds);
        }

        /**
         * Replace a request thread with a fresh one after $n requests (0,
         * the default: never). It finishes the requests it holds first. The
         * program's own thread is never replaced, so with threads(1) this
         * does nothing.
         */
        public static function maxRequests(int $n): void
        {
            self::app(__FUNCTION__)?->maxRequests($n);
        }

        /**
         * Replace a request thread with a fresh one once its PHP memory is
         * at least $limit after a request: bytes, or a string such as '256M'
         * (0, the default: never). As maxRequests(), it does nothing with
         * threads(1).
         */
        public static function maxMemory(int|string $limit): void
        {
            self::app(__FUNCTION__)?->maxMemory($limit);
        }

        /**
         * How much memory the PHP threads may have together before requests
         * wait: bytes, or a string such as '1G' (0: they never wait). The
         * default is three quarters of the container's memory, or of the
         * machine's. Past it a thread that has requests under way begins the
         * next one once one of them has ended. In fiber mode only: in the
         * others a thread has one request at a time.
         */
        public static function maxTotalMemory(int|string $limit): void
        {
            self::app(__FUNCTION__)?->maxTotalMemory($limit);
        }

        /**
         * Fiber mode: a request or a task that has computed for $seconds
         * without waiting (0.005 by default, 0.001 at least) gives way to
         * the others of its thread and goes on after them. Code that must
         * not be interrupted between two steps keeps its turn with
         * Cairo\keepTurn(). 0 turns time slices off. `cairo run
         * --time-slice` overrides it.
         */
        public static function timeSlice(float $seconds): void
        {
            self::app(__FUNCTION__)?->timeSlice($seconds);
            self::changed(__FUNCTION__);
        }

        /**
         * The limits of what the threads share by a name (Sync\Atomic,
         * Sync\Map, Channel::named()), which is outside PHP's memory_limit:
         * $names of each kind (1,024 unless set), $value bytes for one value
         * with its key (1 MiB unless set) and $memory bytes for all of them
         * (64 MiB unless set). A size is bytes, or a string such as '256M'.
         * Call it before the first value is shared.
         */
        public static function sharedLimits(?int $names = null, int|string|null $value = null, int|string|null $memory = null): void
        {
            self::app(__FUNCTION__)?->sharedLimits($names, $value, $memory);
        }

        /**
         * Log every request that takes longer than $seconds, with where its
         * time went: database, HTTP calls, sleeps, PHP itself. 0 (the
         * default) turns it off.
         */
        public static function slowRequests(float $seconds = 1.0): void
        {
            self::app(__FUNCTION__)?->slowRequests($seconds);
        }

        /**
         * Log each route that runs PHP for longer than $seconds without
         * waiting, at most once a minute: work for Cairo\offload(). Fiber
         * mode only. 0 (the default) turns it off.
         */
        public static function heavyRoutes(float $seconds = 0.05): void
        {
            self::app(__FUNCTION__)?->heavyRoutes($seconds);
        }

        /**
         * Development aid: log, with its stack, what keeps a PHP thread busy
         * for more than $seconds without waiting on Cairo, while the servers
         * run: a CPU loop, or a blocking call that Cairo does not hook. 0
         * (the default) turns it off.
         */
        public static function detectBlocking(float $seconds = 0.1): void
        {
            self::app(__FUNCTION__)?->detectBlocking($seconds);
            self::changed(__FUNCTION__);
        }

        /**
         * Development aid: log the static properties that keep a request's
         * state for the next one. $ignore names those that may
         * ('App\Cache::$rows'). It reads every static after each request:
         * keep it off in production.
         *
         * @param list<string> $ignore "Class::$property"
         */
        public static function detectLeaks(bool $on = true, array $ignore = []): void
        {
            self::app(__FUNCTION__)?->detectLeaks($on, $ignore);
        }

        /**
         * Development aid: log the properties that tasks of a thread race
         * for, with the lines of code that make the race. A program that
         * found one exits with status 66. The detector has to be there
         * before PHP compiles any code, so the first call starts the program
         * again with it: make it the first line, or use `cairo run --race`,
         * which needs no code. --race=false turns it off.
         *
         * @param list<string> $ignore "Class::$property"
         */
        public static function detectRaces(bool $on = true, array $ignore = []): void
        {
            self::app(__FUNCTION__)?->detectRaces($on, $ignore);
            self::changed(__FUNCTION__);
        }

        /**
         * Trace every request and gRPC call with OpenTelemetry. What is null
         * comes from the standard variables of the environment
         * (OTEL_SERVICE_NAME, OTEL_EXPORTER_OTLP_ENDPOINT,
         * OTEL_TRACES_SAMPLER); tokens belong there, not in code.
         *
         * @param ?string $service  the service's name in its traces
         * @param ?string $endpoint the collector's address
         * @param ?float  $sample   the share of traces that start here to record, 0 to 1
         */
        public static function tracing(?string $service = null, ?string $endpoint = null, ?float $sample = null): void
        {
            self::app(__FUNCTION__)?->tracing($service, $endpoint, $sample);
        }

        /**
         * Things to reset after every request in isolated mode: objects with
         * a reset() method (Cairo\Resettable, Symfony's ResetInterface) or
         * callables.
         */
        public static function resetAfterRequest(object|callable ...$things): void
        {
            self::app(__FUNCTION__)?->resetAfterRequest(...$things);
        }

        /**
         * Which blocking PHP functions suspend the task instead of blocking
         * its thread: Hook::ALL (the default), Hook::NONE, or Hook::* flags.
         */
        public static function hooks(int $flags): void
        {
            self::app(__FUNCTION__)?->hooks($flags);
            self::changed(__FUNCTION__);
        }

        /**
         * Make the waits of more extensions suspend the task instead of
         * blocking the thread. An entry is an extension's name
         * ("memcached"), one of its functions ("redis:Redis::get") or a PDO
         * driver ("pdo:sqlite"). The tasks of a thread take turns in it: one
         * at a time, or with $perConnection one on each connection. With
         * $concurrent they are inside it at the same time, at your own risk,
         * and $max bounds how many. The extensions that are known to block
         * are listed without a line here (Hook::LOADED).
         *
         * @param list<string> $extensions
         * @param int $max tasks of a thread inside at once, 1 to 64; 0: any number
         */
        public static function nonBlocking(array $extensions, bool $concurrent = false, int $max = 0, bool $perConnection = false): void
        {
            self::app(__FUNCTION__)?->nonBlocking($extensions, $concurrent, $max, $perConnection);
            self::changed(__FUNCTION__);
        }

        /**
         * Leave the waits of these extensions to block the thread, as PHP's
         * own do: for a library that misbehaves when its waits suspend the
         * task. An entry is named as for nonBlocking().
         *
         * @param list<string> $extensions
         */
        public static function blocking(array $extensions): void
        {
            self::app(__FUNCTION__)?->blocking($extensions);
            self::changed(__FUNCTION__);
        }

        /**
         * Whether cairo.yml sets what $setter sets ('threads'), or, for
         * 'http' and 'grpc', whether it declares such a server (which a
         * server made with no address is): for code that has a default of
         * its own and leaves to the file what the file sets. Ask it before
         * the first serve(), as you would set the setting.
         */
        public static function configured(string $setter): bool
        {
            return Main::configured($setter);
        }

        /**
         * How the servers will run their requests, as concurrency(), cairo.yml
         * or the default has it by now: 'fibers', 'isolated' or 'classic'.
         * For code that makes the handlers and does it another way in
         * another mode, or for a handler that asks how it runs.
         */
        public static function mode(): string
        {
            return Main::mode();
        }

        /** Where the setting goes; null on a thread whose copy of the program has it. */
        private static function app(string $setting): ?App
        {
            return Main::settings("Cairo\\Config::$setting()");
        }

        /** The program's own thread takes the setting now. */
        private static function changed(string $setting): void
        {
            if (!Main::$copies) {
                Main::changed($setting);
            }
        }
    }
}
