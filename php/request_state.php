<?php

/**
 * What PHP keeps for a request, where one PHP request serves all of a
 * thread's requests: an isolated thread ends PHP's session and forgets a
 * random seed after each request, and a thread whose requests run side by
 * side refuses PHP's session (internal/sapi/request_state.c) and keeps the
 * default locale apart for each of them, and so does an offload thread for
 * its jobs.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\App;
    use Cairo\Context;

    /** PHP's session on a thread that runs one request at a time. */
    final class Session
    {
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

    // A program sets the save handler of the sessions for its handlers, where
    // they can have one.
    Main::also("the session's save handler", static function (App $app): ?array {
        return $app->isolated() || $app->classic() ? \cairo_session_handler() : null;
    }, static function (array $handler): void {
        session_set_save_handler(...$handler);
    });

    Scheduler::onStart(static function (Scheduler $scheduler): void {
        $app = $scheduler->app();
        if ($app->classic() || Runtime::$commandLine) {
            return;   // the PHP request is the request's own, or the script's
        }
        if (!$app->isolated()) {
            \cairo_session_refuse();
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
        $end();   // a session that session.auto_start began with the thread is no visitor's
        $scheduler->afterRequest($end);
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
