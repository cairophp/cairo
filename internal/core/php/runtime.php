<?php
/**
 * Cairo runtime: where the PHP half of Cairo starts.
 *
 * Every PHP thread runs this file. It loads the core's files next to it (the
 * declaration, contexts, channels, tasks and the fiber scheduler), then the
 * files the extensions registered, and then the user's server.php, which
 * returns a Cairo\App describing the servers. On the boot thread that
 * description is sent to Go (the declare phase). On worker threads the file
 * then runs the fiber scheduler: each request runs in its own Fiber, and a
 * fiber that waits on Go-backed I/O is suspended so the thread can run others.
 * Under `cairo php` there is no server.php: the script of the command line
 * runs under the scheduler as the thread's one request, in a fiber. Under
 * `cairo run` the boot thread runs the program (main.php), and the others
 * have its servers from it.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\App;

    require_once __DIR__ . '/loader.php';

    function main(): void
    {
        // Go names the files of the extensions (RegisterPHP in internal/core):
        // those to load at start, and the classes whose first use loads the others.
        $info = \cairo_info();
        Runtime::$config = $info['config'] ?? null;
        $onUse = autoload($info);
        if ($info['mode'] === 'cli') {
            Runtime::$commandLine = true;
            load($info);
            // Cairo's files are removed once the script begins (goCLILoaded),
            // so what a first use would load is loaded now.
            foreach (array_unique($onUse) as $file) {
                Runtime::loadOnUse($file);
            }
            cli($info);
            return;
        }
        if ($info['reloaded']) {
            // The code has changed since the server started (Engine.Reload):
            // opcache compares every file it has with the one on disk,
            // whatever php.ini says, or this thread would run the old code.
            // Before PHP 8.4 the thread compiles for itself (opcache_times.c).
            \cairo_see_new_code();
        }
        if ($info['late'] && !firstJob()) {
            return;
        }
        if ($info['program']) {
            Runtime::$mode = $info['mode'] === 'declare' ? '' : $info['mode'];   // before the files that ask for it
            load($info);
            Main::$program = true;
            if ($info['mode'] === 'declare') {
                Main::run($info);
                return;
            }
            try {
                $app = MainCode::unpack(\cairo_code_get());
            } catch (ProgramChanged $e) {
                \cairo_log('cairo: ' . $e->getMessage());
                \cairo_spec('');   // this thread ends here, and the process starts anew
            }
            serve($app);
            return;
        }
        $entry = $info['entry'] ?? null;
        if ($entry !== null && $info['mode'] !== 'declare') {
            // The entry serves this thread's requests itself and loads what
            // it needs; an App back is for the scheduler after all.
            $app = $entry($info);
            if ($app === null) {
                return;
            }
        }
        load($info);
        Runtime::$mode = $info['mode'];
        // The served file is the script, as under any server: a framework's
        // front controller finds itself there (Symfony's autoload_runtime.php).
        $_SERVER['SCRIPT_FILENAME'] = $info['server'];
        $app ??= $entry !== null ? $entry($info) : (static fn (string $file): mixed => require $file)($info['server']);
        if (Runtime::$mode === '') {
            return;   // the file served its App itself
        }
        if (!$app instanceof App) {
            throw new \RuntimeException($info['server'] . ' must return a Cairo\App (a file that makes its own servers, or none, is a program: `cairo run`)');
        }
        serve($app);
    }

    /**
     * An offload thread of an app that named no number of them
     * (App::offloadThreads(), --offload-threads) waits here for its first
     * job before it runs server.php: the app boots on a thread that has a
     * job to run, and on none when the app never calls offload(). The job is
     * left for OffloadWorker::run(). False when the thread was told to end
     * first.
     */
    function firstJob(): bool
    {
        do {
            $event = \cairo_next_event(true);   // null: woken for nothing
            $type = $event['type'] ?? null;
        } while ($type !== 'offload' && $type !== 'shutdown');
        Runtime::$first = $event;
        return $type === 'offload';
    }

    /**
     * `cairo php`: the script of the command line, under the scheduler.
     *
     * @param array<string, mixed> $info
     */
    function cli(array $info): void
    {
        if ($info['script'] === 0) {
            \cairo_cli_script();   // not scheduled: the thread's own code, as under PHP
            return;
        }
        // The script is this thread's one request, which is what
        // 'isolated' says of a thread: it may wait with its only fiber.
        $scheduler = new Scheduler((new App())->concurrency('isolated'));
        if (!$scheduler->script($info['script'], static fn () => \cairo_cli_script())) {
            file_put_contents('php://stderr', "cairo: the script waits and nothing can wake it: every fiber is asleep, or code with an event loop of its own suspended one. CAIRO_SCHEDULER=off runs a script outside Cairo's scheduler\n");
            exit(255);
        }
    }

    /**
     * Declare $app's servers and serve them on this thread, until the server
     * stops. server.php returns its App and Cairo calls this; a framework's
     * runner that never returns to server.php calls it itself (App::serve()).
     */
    function serve(App $app): void
    {
        if (Runtime::$mode === '') {
            throw new \LogicException('Cairo\App::serve(): the thread serves already, or is not a thread of cairo serve');
        }
        $mode = Runtime::$mode;
        Runtime::$mode = '';
        // A classic thread checks its declaration in its first PHP request.
        // Its later ones skip it when every route is scripts(): they run the
        // same server.php, and a handler id then names no closure of it that
        // could have changed since (Go names the script).
        if (!\cairo_thread_checked() || !$app->scriptsOnly()) {
            \cairo_spec(json_encode($app->spec(), JSON_THROW_ON_ERROR | JSON_UNESCAPED_SLASHES));
            if ($app->classic() && $app->scriptsOnly()) {
                \cairo_thread_check_passed();
            }
        }
        if ($mode === 'serve') {
            (new Scheduler($app))->run();
        } elseif ($mode === 'offload') {
            (new OffloadWorker())->run();
        }
    }
}

namespace {
    \Cairo\Internal\main();
}
