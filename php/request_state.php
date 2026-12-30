<?php

/**
 * What PHP keeps for a request, where one PHP request serves all of a
 * thread's requests: an isolated thread ends PHP's session and forgets a
 * random seed after each request, and a thread whose requests run side by
 * side keeps PHP's session (internal/sapi/fiber_session.c) and the default
 * locale apart for each of them. An offload thread keeps the locale apart
 * for its jobs.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\Context;

    /**
     * PHP's session: the request's own on a thread that runs its requests
     * side by side too (fiber_session.c).
     */
    final class Session
    {
        /** Whether a request on a thread of fibers starts its session as it begins (session.auto_start). */
        private static bool $starts = false;

        /** The least time that saving a session gets, whatever became of its request (CAIRO_SESSION_SAVE_NS in request_state.h). */
        private const SAVE_SECONDS = 5.0;

        /**
         * Writes and closes the session that the running request has open:
         * HttpAnswer calls it before the answer goes, because the visitor's
         * next request can come as soon as they have it.
         */
        public static function save(): void
        {
            if (\cairo_session_open()) {
                self::under(static fn () => \cairo_session_save());
            }
        }

        /** A thread's requests run side by side: each has a session of its own. */
        public static function share(): void
        {
            self::$starts = \cairo_session_share();
        }

        /** A request of such a thread has its cookies. */
        public static function begin(): void
        {
            if (self::$starts) {
                \cairo_session_auto_start();
            }
        }

        /**
         * The running request of such a thread started its session: called
         * from C, once. The answer saves it (HttpAnswer), and what runs
         * after the answer can open it again: what is open as the request
         * ends is saved then, as PHP does.
         */
        public static function began(): void
        {
            Context::own()->root()->atEnd(self::save(...));
        }

        /**
         * Runs $end under a context that the end of the request does not
         * end: a save handler that waits (for Redis, a database) stores the
         * session of a request whose client left or whose time is up too, as
         * under PHP-FPM. The page is not the worse for one that fails.
         */
        public static function under(\Closure $end): void
        {
            $request = Context::current();
            $left = $request->remaining();
            $save = $request->withoutCancel($left < PHP_INT_MAX ? max(self::SAVE_SECONDS, $left) : PHP_INT_MAX);
            try {
                \cairo_guard(static fn () => $save->run($end));
            } catch (\Throwable $e) {
                \cairo_log('cairo: closing the session failed: ' . $e);
            }
        }
    }

    // A program sets the save handler of the sessions for its handlers.
    Main::also("the session's save handler", static function (): ?array {
        return \cairo_session_handler();
    }, static function (array $handler): void {
        session_set_save_handler(...$handler);
    });

    // Before the app's first file is compiled (internal/sapi/sapi_name.c).
    \cairo_sapi_name_of_program(Runtime::$mode === 'serve');

    Scheduler::onStart(static function (Scheduler $scheduler): void {
        if ($scheduler->classic || Runtime::$commandLine) {
            return;   // the PHP request is the request's own, or the script's
        }
        if (!$scheduler->isolated) {
            Session::share();
            // A framework sets the default locale for each request, and PHP's
            // formatters read it in C: it is the request's own, as under
            // PHP-FPM. False without ext/intl.
            \cairo_local_ini('intl.default_locale');
            return;
        }
        // The answer closed the session (HttpAnswer): one that is open here
        // was opened by what ran after it, or by a call that is no page.
        $end = static function (): void {
            if (\cairo_session_open()) {
                Session::under(static fn () => \cairo_request_state_end());
                return;
            }
            try {
                \cairo_request_state_end();   // lets go of a save handler, whose destructor can throw
            } catch (\Throwable $e) {
                \cairo_log('cairo: closing the session failed: ' . $e);
            }
        };
        $end();   // a session that server.php opened is no visitor's
        $scheduler->afterRequest($end);
    });

    // With one PHP thread a program's own thread answers its requests. A
    // session of the program's own is saved as the program ends.
    Main::onAlone(static function (Scheduler $scheduler): void {
        \cairo_sapi_name_beside();
        if (!$scheduler->isolated && !$scheduler->classic) {
            Session::share();
            Session::began();
        }
    }, static function (): void {
        \cairo_sapi_name_of_program(false);
    });

    // An offload thread runs the jobs of every request: each job begins
    // with the default locale that the thread had before its first job, and
    // with no seed of mt_srand(), as a request does.
    OffloadWorker::onStart(static function (OffloadWorker $worker): void {
        $locale = ini_get('intl.default_locale');   // false without ext/intl
        $worker->beforeJob(static function () use ($locale): void {
            if ($locale !== false) {
                \cairo_locale_reset($locale);
            }
            \cairo_random_forget();
        });
    });
}
