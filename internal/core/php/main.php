<?php
/**
 * A program (`cairo run`): a PHP file that runs once, from top to bottom, on
 * a thread of its own, as a Go program's main does. It is the one request of
 * that thread's scheduler (Scheduler::main()), so what it and its tasks wait
 * for suspends their fibers. It may make servers and serve them: at the
 * first serve() the threads that answer their requests start, each with a
 * copy of the handlers (main_code.php). With one thread the requests run
 * beside the program.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\App;
    use Cairo\Channel;
    use Cairo\Context;

    /** @internal */
    final class Main
    {
        /** What the program's servers are collected in; null on every thread but the program's. */
        public static ?App $app = null;
        /** The request that the program is: a task of its own that fails ends it. */
        public static int $id = 0;
        /** Which version of its file the program runs (MainCode::version()). */
        public static string $version = '';
        /** @var ?\WeakMap<object, array{array{class-string, string}, list<mixed>}> a thing that all threads share by its name => what returns it on another thread */
        public static ?\WeakMap $named = null;
        /** @var array<string, array{\Closure(App): mixed, \Closure(mixed): void}> what an extension keeps for a whole thread: what reads it here, and what sets it on another thread */
        public static array $also = [];
        /** The program's file runs in it. */
        private static ?\Fiber $file = null;
        /** Closed at the file's first wait, or its first serve(): the serve() calls of its tasks begin then. Null after. */
        private static ?Channel $began = null;
        /** The servers are fixed: Go has their declaration. */
        private static bool $declared = false;
        /** The program has ended, and its thread goes on for the requests. */
        private static bool $over = false;
        /** The process is to end, and its servers have stopped. */
        private static bool $stop = false;
        /** A serve() of the file's own has returned: what it does now is its way out. */
        private static bool $served = false;
        /** What the file waited in as the last serve() returned (Scheduler::waitOf()), where that was a task's. */
        private static ?string $left = null;
        /** How many serve() calls have not returned. */
        private static int $serving = 0;
        /** @var array<string, true> the servers that serve() was called for, by kind and index */
        private static array $asked = [];
        /** @var array<string, array<string, list<array{0: string, 1: list<mixed>, 2: string}>>> what cairo.yml sets of a server, by its kind and address, until the program makes it */
        private static array $inFile = ['http' => [], 'grpc' => []];
        /** @var array<string, string> the address of cairo.yml's first server of a kind */
        private static array $first = [];

        /** @param array<string, mixed> $info */
        public static function run(array $info): void
        {
            foreach (['http', 'grpc'] as $kind) {
                foreach (Runtime::$config[$kind] ?? [] as $server) {
                    self::$inFile[$kind][$server['listen']] = $server['calls'];
                    self::$first[$kind] ??= $server['listen'];
                }
                if (Runtime::$config !== null) {
                    Runtime::$config[$kind] = [];
                }
            }
            self::$app = new App();
            // The program's own thread has what cairo.yml sets too, and runs
            // the tasks side by side whatever mode the requests have.
            if (Runtime::$config !== null) {
                Runtime::$config['app'] = array_values(array_filter(Runtime::$config['app'], static fn (array $call): bool => $call[0] !== 'concurrency'));
            }
            $app = $info['alone'] ? self::$app : new App();
            Runtime::$config = null;
            self::$id = \cairo_main_begin();
            $scheduler = new Scheduler($app);
            self::$began = new Channel();
            self::$version = MainCode::version($info['server']);
            $_SERVER['PHP_SELF'] = $_SERVER['SCRIPT_NAME'] = $_SERVER['SCRIPT_FILENAME'] = $_SERVER['PATH_TRANSLATED'] = $_SERVER['argv'][0];
            $scheduler->main(self::$id, static function () use ($info): void {
                self::$file = \Fiber::getCurrent();
                try {
                    program($info['server']);
                } catch (Context\Canceled $e) {
                    self::$stop || throw $e;
                } catch (Context\TaskFailed) {
                    exit(255);   // as PHP ends for an exception that nobody caught, which the log has from the task
                }
            });
        }

        /** Between two turns of the program's loop, where every fiber waits: whether this has woken one. */
        public static function turn(Scheduler $scheduler, Context $program): bool
        {
            if (self::$began !== null && self::$serving > 0 && $scheduler->waitOf(self::$file, self::$id) !== null) {
                self::begin();
                return true;
            }
            if (self::$stop && self::$serving === 0 && self::$left !== null && self::$left === $scheduler->waitOf(self::$file, self::$id)) {
                // The end of the servers did not end this wait, and the
                // process ends: nothing else would. Of a wait that began
                // after it, the program's way out, it is the grace time.
                self::$left = null;
                $program->ended('canceled');
                $scheduler->waits->end($program);
                \cairo_main_cancel();
                return true;
            }
            return false;
        }

        /** The process ends, and its servers have stopped. */
        public static function stop(): void
        {
            self::$stop = true;
        }

        /**
         * A server that the program makes: the App it belongs to, its
         * address, and what cairo.yml sets of it.
         *
         * @return array{App, string, list<array{0: string, 1: list<mixed>, 2: string}>}
         */
        public static function server(string $kind, object $server, ?string $listen): array
        {
            if (self::$app === null) {
                throw new \LogicException('a program makes its servers before it serves: start the file with `cairo run`, and make no server in a request');
            }
            $listen ??= self::$first[$kind] ?? throw new \LogicException("cairo.yml declares no $kind server: name the address to listen on");
            self::$app->adopt($kind, $server);
            $calls = self::$inFile[$kind][$listen] ?? [];
            unset(self::$inFile[$kind][$listen]);
            return [self::$app, $listen, $calls];
        }

        /** Refuses what comes after the threads have their copies of the servers. */
        public static function open(App $app): void
        {
            if (self::$declared && $app === self::$app) {
                throw new \LogicException('the program\'s servers have started: make every server, with its routes and services, before the first serve(), or before the program waits for something while a task serves');
            }
        }

        /** serve() of a server: returns once it has stopped, its last requests answered. */
        public static function serve(string $kind, object $server): void
        {
            if (self::$app === null || !self::isCaller()) {
                throw new \LogicException('serve() is for the program that made the server');
            }
            $index = self::$app->indexOf($kind, $server);
            if (isset(self::$asked["$kind $index"])) {
                throw new \LogicException('this server is served already');
            }
            self::$asked["$kind $index"] = true;
            $scheduler = Scheduler::instance();
            $own = \Fiber::getCurrent() === self::$file;
            self::$serving++;
            try {
                if (!$own && self::$began !== null) {
                    foreach (self::$began as $_) {   // nothing is sent: until it is closed
                    }
                }
                self::declare();
                $scheduler->call('server.serve', ['kind' => $kind, 'index' => $index]);
                if (self::$over) {
                    \cairo_suspend();   // the program has ended: nothing of it goes on
                }
            } finally {
                self::$serving--;
                self::$served = self::$served || $own;
                self::$left = self::$served ? null : $scheduler->waitOf(self::$file, self::$id);
            }
        }

        /** shutdown() of a server: returns once its last requests are answered, or the context of the caller has ended. */
        public static function shutdown(string $kind, object $server): void
        {
            if (self::$app === null || !self::isCaller()) {
                throw new \LogicException('shutdown() is for the program that made the server: a handler asks it to, on a channel with a name');
            }
            Scheduler::instance()->call('server.shutdown', ['kind' => $kind, 'index' => self::$app->indexOf($kind, $server)]);
        }

        /** Whether the code that runs is the program's, in its file or in a task, and no request's. */
        public static function isCaller(): bool
        {
            return self::$id !== 0 && Context::current()->requestId === self::$id;
        }

        /**
         * The program has ended, and this thread also answers its requests:
         * those in flight are answered first, and what they left running is
         * finished, as it is where the requests have threads of their own.
         */
        public static function finish(): void
        {
            if (!self::$declared || ($scheduler = Scheduler::instance())->app() !== self::$app) {
                return;
            }
            self::$over = true;
            (new Context(self::$id, null))->withoutCancel(PHP_INT_MAX)->run(static function () use ($scheduler): void {
                $scheduler->call('server.stop', []);
                $scheduler->finishBeside(self::$id);
            });
        }

        /** Go gets the declaration, and the threads that answer start. */
        private static function declare(): void
        {
            if (self::$declared) {
                return;
            }
            foreach (self::$inFile as $kind => $servers) {
                foreach ($servers as $listen => $_) {
                    \cairo_log("cairo: cairo.yml has settings for the $kind server on $listen, which the program does not make");
                }
            }
            $alone = Scheduler::instance()->app() === self::$app;
            // Alone, an offload thread needs the program's files all the same.
            \cairo_code_put(MainCode::pack($alone ? null : self::$app, (string) get_included_files()[0]));
            \cairo_spec(json_encode(self::$app->spec(), JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES));
            self::$declared = true;
            if (self::$began !== null) {
                self::begin();
            }
        }

        private static function begin(): void
        {
            [$began, self::$began] = [self::$began, null];
            $began->close();
        }

        /**
         * Notes that $how returns $shared, which has a name, on any thread:
         * so a handler that has it gets the one of its own thread.
         *
         * @template T of object
         * @param T $shared
         * @param array{class-string, string} $how
         * @return T
         */
        public static function named(object $shared, array $how, mixed ...$args): object
        {
            if (self::$app !== null) {
                self::$named ??= new \WeakMap();
                self::$named[$shared] = [$how, $args];
            }
            return $shared;
        }

        /**
         * What an extension keeps for a whole thread and a program sets for
         * its handlers too: $give reads it on the program's thread, for the
         * servers of an App, and $take sets it on another.
         *
         * @param \Closure(App): mixed $give
         * @param \Closure(mixed): void $take
         */
        public static function also(string $name, \Closure $give, \Closure $take): void
        {
            self::$also[$name] = [$give, $take];
        }
    }

    /** The program has ended (cairo_main_ended()). */
    function finish(): void
    {
        Main::finish();
    }

    /** Runs the program's file, outside every class: a closure it makes has no scope. */
    function program(string $file): void
    {
        \cairo_main_script($file);
    }
}
