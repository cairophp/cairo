<?php

// A program that sets its process, and serves what shows the settings.

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

use function Cairo\go;
use function Cairo\sleep;

final class Kept
{
    /** @var list<string> */
    public static array $names = [];
    public static int $resets = 0;
}

echo "main\n";
Config::threads((int) getenv('THREADS'));
Config::offloadThreads(1);
Config::concurrency(getenv('MODE'));
Config::slowRequests(0.05);
Config::detectLeaks();
Config::maxRequests(20);
Config::resetAfterRequest(static function (): void {
    Kept::$resets++;
});

$http = new Server(getenv('CAIRO_HTTP'));
$http->get('/slow', static function (): Response {
    sleep(0.1);
    return Response::text('slow');
});
$http->get('/keeps/{name}', static function (Request $request): Response {
    Kept::$names[] = $request->param('name');
    return Response::text('kept');
});
$http->get('/resets', static fn (): Response => Response::text((string) Kept::$resets));
$http->get('/late', static function (): Response {
    try {
        Config::maxMemory('1M');
    } catch (LogicException $e) {
        return Response::text($e->getMessage());
    }
    return Response::text('a request changed a setting');
});
go(static function (): void {
    echo "task\n";
});
$http->serve();
echo "end\n";
