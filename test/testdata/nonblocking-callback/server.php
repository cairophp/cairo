<?php

// An extension that takes turns and calls PHP back: a user function of
// SQLite, as the handler of an AMQP consumer or of a Gearman worker is.
// The callback waits for a task that uses the extension itself.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;

$app = new App();
$app->nonBlocking(['sqlite3']);
if ($mode = getenv('CAIRO_CONCURRENCY')) {
    $app->concurrency($mode);
}
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

// SELECT lookup(41), where lookup() asks a task for 41 + 1, which the task
// asks SQLite for: another database, or with ?same= the one whose query
// called lookup(). Waited for 3 seconds at most.
$http->get('/callback', function (Request $req, Context $ctx): Response {
    $start = microtime(true);
    $db = new SQLite3(':memory:');
    $same = $req->query('same') !== null;
    $db->createFunction('lookup', static function (int $n) use ($db, $same): int {
        return await(async(static function () use ($n, $db, $same): int {
            return (int) ($same ? $db : new SQLite3(':memory:'))->querySingle('SELECT ' . $n . ' + 1');
        }));
    });
    try {
        $got = $ctx->withTimeout(3.0)->run(static fn (): mixed => $db->querySingle('SELECT lookup(41)'));
    } catch (Throwable $e) {
        $got = $e::class;
    }
    return Response::json(['got' => $got, 'took' => round(microtime(true) - $start, 3)]);
});

return $app;
