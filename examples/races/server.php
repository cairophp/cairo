<?php

// The race detector: `cairo run --race examples/races/server.php`. The
// requests of a PHP thread share its static properties and the services made
// here, and another request runs whenever one waits. Ask a route of the
// first group twice at the same moment, and the detector logs the property
// with the three lines of code that race for it. The second group has the
// same routes done right, which it says nothing of.

declare(strict_types=1);

use Cairo\Config;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Sync\Mutex;
use Cairo\Sync\Once;

use function Cairo\sleep;

final class Stock
{
    public static int $left = 1000;
    public static int $safe = 1000;
    public static ?Mutex $lock = null;
}

final class CurrentUser
{
    public static string $name = '';
}

final class Client
{
    public static ?Client $shared = null;
    public static ?Once $once = null;

    public static function connect(): self
    {
        sleep(0.05); // a handshake
        return new self();
    }
}

final class Greeter
{
    private string $name = '';

    public function greet(string $name): string
    {
        $this->name = $name;
        sleep(0.05); // a query
        return 'hello ' . $this->name;
    }
}

Config::threads(1);
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

// ---- races ------------------------------------------------------------------

// A stale write: two requests read 1000, and both write 999.
$http->get('/buy', function (): Response {
    $left = Stock::$left;
    sleep(0.05); // the payment
    Stock::$left = $left - 1;
    return Response::text((string) Stock::$left);
});

// Another request's value: the answer names whoever asked last.
$http->get('/hello/{name}', function (Request $r): Response {
    CurrentUser::$name = $r->param('name');
    sleep(0.05); // a query
    return Response::text('hello ' . CurrentUser::$name);
});

// Made twice: both requests find no client yet, and both connect.
$http->get('/client', function (): Response {
    Client::$shared ??= Client::connect();
    return Response::text('connected');
});

// The same as a static: one service for all requests, with a request's name
// in it.
$greeter = new Greeter();
$http->get('/greet/{name}', fn (Request $r): Response => Response::text($greeter->greet($r->param('name'))));

// ---- the same, done right ---------------------------------------------------

// One step with no wait in it: nobody comes between the read and the write.
$http->get('/safe/buy', function (): Response {
    sleep(0.05);
    Stock::$safe--;
    return Response::text((string) Stock::$safe);
});

// Or a lock, where the wait has to be in the middle.
Stock::$lock = new Mutex();
$http->get('/safe/pay', fn (): Response => Stock::$lock->with(function (): Response {
    $left = Stock::$safe;
    sleep(0.05);
    Stock::$safe = $left - 1;
    return Response::text((string) Stock::$safe);
}));

// What belongs to a request is kept with the request.
$http->get('/safe/hello/{name}', function (Request $r, Context $ctx): Response {
    $ctx->set('user', $r->param('name'));
    sleep(0.05);
    return Response::text('hello ' . Context::current()->get('user'));
});

// Or in an object of its own.
$http->get('/safe/greet/{name}', fn (Request $r): Response => Response::text((new Greeter())->greet($r->param('name'))));

// Made once: the second request waits for the first one's client.
Client::$once = new Once();
$http->get('/safe/client', function (): Response {
    Client::$once->value(Client::connect(...));
    return Response::text('connected');
});

$http->serve();
