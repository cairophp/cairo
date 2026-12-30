<?php
/**
 * What loads the runtime, and tells its files from the app's: runtime.php
 * starts with it, and an entry that serves a thread's requests with less
 * (Options.Entry) loads the rest of the runtime with it when it needs it.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    /** Cairo's own PHP files: runtime.php, this one and those they load at start. */
    final class Runtime
    {
        /** @var array<string, true> */
        public static array $files = [];
        /** declare, serve or offload until serve() has run; '' after */
        public static string $mode = '';
        /** `cairo php`: one script on one thread, and no server. */
        public static bool $commandLine = false;
        /** @var ?array<string, mixed> an event that was taken before the loop that runs it: the entry's, or the job an offload thread waited for */
        public static ?array $first = null;
        /** @var ?array<string, mixed> what cairo.yml declares (config.File.Declaration in Go), for each App to start from; null: no file */
        public static ?array $config = null;
        /** @var array<string, string> class => file: what loads on first use */
        public static array $onUse = [];

        /**
         * What this directory has loaded by now is the runtime; the server
         * file and what loads after it counts as the app.
         */
        public static function mark(): void
        {
            self::$files = array_fill_keys(array_filter(get_included_files(), static fn (string $file): bool => dirname($file) === __DIR__), true);
        }

        /**
         * Loads $file of this directory, on the first use of a class of
         * its own: the runtime's as the files before it are, so the hard
         * stop does not land in the middle of what it keeps (a pool's
         * count of connections).
         */
        public static function loadOnUse(string $file): void
        {
            self::$files[__DIR__ . '/' . $file] = true;
            require_once __DIR__ . '/' . $file;
        }

        /**
         * Loads what is still to be loaded on first use: from here on
         * Cairo's classes are the thread's, whoever uses one first.
         */
        public static function loadRest(): void
        {
            foreach (self::$onUse as $file) {
                // PHP's own list is a program's by now, without these files.
                if (!isset(self::$files[__DIR__ . '/' . $file])) {
                    self::loadOnUse($file);
                }
            }
            self::$onUse = [];
        }
    }

    /**
     * Called inside the running fiber when Go interrupts the thread because a
     * request's deadline passed (see cairo_on_interrupt in cairo.c): the
     * deadline that the fiber's code, in $file, is to be stopped for, on
     * hrtime()'s clock, or 0 when it is not to be stopped.
     */
    function interrupt(?string $file): int
    {
        if ($file !== null && isset(Runtime::$files[$file])) {
            return 0;   // never inside Cairo's runtime (it answers the request); Go pokes again
        }
        if (!class_exists(\Cairo\Context::class, false)) {
            return 0;   // a classic thread's next PHP request, before it loaded the context: no request runs yet
        }
        // A client that left has ended the context as canceled: its code is
        // stopped at the deadline all the same.
        $context = \Cairo\Context::owner();
        return !$context->answered() && $context->overdue() ? $context->deadlineTick() : 0;
    }

    /**
     * Loads the whole runtime: the core's files, then those the extensions
     * registered (RegisterPHP in internal/core). An entry that serves its
     * requests with less (Options.Entry) calls this when it needs the rest.
     *
     * @param array<string, mixed> $info what cairo_info() says of the thread
     */
    function load(array $info): void
    {
        foreach (['configured', 'app_limits', 'app_servers', 'app', 'context_errors', 'context_end', 'context', 'channel', 'async', 'tasks', 'offload', 'waits', 'scheduler', 'go', 'main'] as $file) {
            require_once __DIR__ . '/' . $file . '.php';
        }
        require_once __DIR__ . '/defer.php';
        foreach ($info['php'] as $file) {
            require_once __DIR__ . '/' . $file;
        }
        Runtime::mark();
    }

    /**
     * Loads the files of the classes that load on first use (RegisterPHP
     * in internal/core) on that first use.
     *
     * @param array<string, mixed> $info what cairo_info() says of the thread
     */
    function autoload(array $info): void
    {
        $onUse = $info['classes'] + ['Cairo\\Config' => 'config.php', 'Cairo\\RequestLocal' => 'request_local.php', 'Cairo\\World' => 'world.php', 'Cairo\\Sync\\WaitGroup' => 'waitgroup.php', 'Cairo\\Sync\\Group' => 'waitgroup.php', 'Cairo\\Sync\\Mutex' => 'sync.php', 'Cairo\\Sync\\Semaphore' => 'sync.php', 'Cairo\\Sync\\Once' => 'once.php', 'Cairo\\Sync\\Cond' => 'sync.php', 'Cairo\\Internal\\SharedLocks' => 'sync.php', 'Cairo\\Sync\\Atomic' => 'atomic.php', 'Cairo\\Sync\\Map' => 'shared.php', 'Cairo\\Internal\\SharedChannel' => 'shared.php', 'Cairo\\Internal\\Shared' => 'shared.php',
            'Cairo\\Internal\\MainCode' => 'main_code.php', 'Cairo\\Internal\\ProgramChanged' => 'main_code.php', 'Cairo\\Internal\\MainState' => 'main_state.php', 'Cairo\\Internal\\MainValues' => 'main_values.php', 'Cairo\\Internal\\MainObjects' => 'main_values.php', 'Cairo\\Internal\\Copied' => 'main_values.php', 'Cairo\\Internal\\NotCopied' => 'main_values.php'];
        spl_autoload_register(static function (string $class) use ($onUse): void {
            if (isset($onUse[$class])) {
                Runtime::loadOnUse($onUse[$class]);
            }
        });
        Runtime::$onUse = $onUse;
    }
}
