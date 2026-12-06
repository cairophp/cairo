<?php

/**
 * What PHP keeps for a request, where one PHP request serves all of a
 * thread's requests: an isolated thread ends PHP's session and forgets a
 * random seed after each request, and a thread whose requests run side by
 * side refuses PHP's session (internal/sapi/request_state.c) and keeps the
 * default locale apart for each of them.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    Scheduler::onStart(static function (Scheduler $scheduler): void {
        $app = $scheduler->app();
        if ($app->classic() || PHP_SAPI === 'cli') {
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
        $end = static function (): void {
            try {
                \cairo_request_state_end();
            } catch (\Throwable $e) {
                error_log('cairo: closing the session failed: ' . $e);
            }
        };
        $end();   // a session that session.auto_start began with the thread is no visitor's
        $scheduler->afterRequest($end);
    });
}
