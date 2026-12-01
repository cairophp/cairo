<?php

// A deadline that passes in the middle of a PDO pgsql query ends the query's
// wait with Context\DeadlineExceeded. The connection is shut then: the server
// still answers the query, and that answer must not become the next one's.

declare(strict_types=1);

use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;

return function ($http): void {
    // The query takes ?sleep= seconds under a deadline of 0.2 s. With
    // ?busy, two other tasks hold the thread across the deadline and for
    // 0.15 s after it, the second one ready before the query's fiber is:
    // the answer of a query of 0.25 s is in the socket by the time that
    // fiber runs and finds its deadline passed.
    $http->get('/pgsql/deadline', function (Request $req): Response {
        $pdo = new PDO((string) getenv('CAIRO_TEST_PGSQL'), (string) getenv('CAIRO_TEST_PGSQL_USER'), (string) getenv('CAIRO_TEST_PGSQL_PASSWORD'), [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]);
        $hold = static function (float $after, float $for): void {
            Cairo\sleep($after);
            for ($until = microtime(true) + $for; microtime(true) < $until;) {
            }
        };
        if ($req->query('busy') !== null) {
            async(static fn () => $hold(0.15, 0.06));
            async(static fn () => $hold(0.19, 0.15));
        }
        $start = hrtime(true);
        try {
            Context::current()->withTimeout(0.2)->run(fn () => $pdo->query(sprintf("SELECT 'old' FROM pg_sleep(%.2F)", (float) ($req->query('sleep') ?? '1'))));
            $cut = 'none';
        } catch (Context\DeadlineExceeded) {
            $cut = 'deadline';
        }
        $took = (hrtime(true) - $start) / 1e9;
        try {
            $next = 'answered ' . var_export($pdo->query("SELECT 'new'")->fetchColumn(), true);
        } catch (PDOException) {
            $next = 'failed';
        }
        return Response::json(['cut' => $cut, 'seconds' => round($took, 2), 'next' => $next]);
    });
};
