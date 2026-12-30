<?php

declare(strict_types=1);

// The scripts of site/, each a PHP request of its own, beside handlers on the
// same PHP threads.

use Cairo\Config;
use Cairo\Http\{Request, Response, Server};
use Cairo\Middleware;

Config::concurrency(getenv('CAIRO_CONCURRENCY') ?: 'fibers');

final class Witness
{
    public static int $gone = 0;

    public function __destruct()
    {
        self::$gone++;
    }
}

$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');
$http->use(Middleware::timeout((float) (getenv('CAIRO_TIMEOUT') ?: 10)));
$http->get('/usage', fn () => Response::text((string) memory_get_usage()));
$http->get('/echoed', fn (Request $r) => new Response(200, ['X-Echoed' => $r->query('n')], 'echoed ' . $r->query('n')));
// A request that is under way while scripts begin and end beside it.
$http->get('/beside', function () {
    $witness = new Witness();
    $before = Witness::$gone;
    \Cairo\sleep(0.3);
    $during = Witness::$gone - $before;
    unset($witness);

    return Response::text("beside $during " . (Witness::$gone - $before));
});
$http->scripts(__DIR__ . '/site');
$http->serve();
