<?php

// Native functions: Go code that is compiled into the binary and called
// from PHP as a function. What Go registers as geo.distance is the PHP
// function Native\Geo\distance(), and the fields of its argument in Go
// are its parameters. geo/geo.go has the two of this example:
// geo.distance only computes, so it is a quick function and runs on the
// PHP thread that calls it, and geo.geocode asks a service, so it runs in
// Go while its fiber is suspended and the thread serves the other
// requests. `cairo funcs` lists what a binary has, and `cairo funcs
// --stubs DIR` writes the functions as stubs for an IDE.
// Native::call('geo.distance', ['from' => ..., 'to' => ...]) is the same
// call with the name as a string.
//
// And the other way: Go calls PHP. handle() declares a handler by
// name, which the app's Go code calls with cairo.Call(). geo/stores.go asks
// for the stores when the server has started (cairo.OnStart) and keeps a
// copy in Go, which geo.nearest reads.
//
// A route can be Go's alone: geo/routes.go registers geo.near with
// cairo.Route(), and new GoRoute('geo.near') below has Go's HTTP server
// answer /near/{point} by itself, with no PHP. The class names the
// language, and the server does not start where the binary's geo.near is
// not Go's.
//
// A binary has these when it is built with the tag `examplefuncs`
// (cmd/cairo/examplefuncs.go imports the package).

declare(strict_types=1);

use Cairo\Context;
use Cairo\Http\GoRoute;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Middleware;
use Cairo\NativeException;

use function Cairo\handle;
use function Native\Geo\distance;
use function Native\Geo\geocode;
use function Native\Geo\nearest;

/**
 * "30.04,31.24" as a point. What is not two numbers is a point that
 * geo.distance refuses.
 *
 * @return array{lat: float, lng: float}
 */
function point(?string $text): array
{
    $parts = explode(',', $text ?? '');
    if (count($parts) !== 2 || !is_numeric($parts[0]) || !is_numeric($parts[1])) {
        return ['lat' => 1000.0, 'lng' => 1000.0];
    }
    return ['lat' => (float) $parts[0], 'lng' => (float) $parts[1]];
}


// What Go asks for with cairo.Call(ctx, "stores.all", nil, &list). A
// handler runs as a request does, in a fiber, under the caller's deadline:
// in an app these are rows of its database.
handle('stores.all', fn (array $args, Context $ctx): array => [
    ['name' => 'Zamalek', 'lat' => 30.0609, 'lng' => 31.2197],
    ['name' => 'Alexandria', 'lat' => 31.2001, 'lng' => 29.9187],
    ['name' => 'Aswan', 'lat' => 24.0889, 'lng' => 32.8998],
]);

$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');
$http->use(Middleware::timeout((float) (getenv('CAIRO_TIMEOUT') ?: 5)));

// /distance?from=30.04,31.24&to=31.20,29.92
$http->get('/distance', function (Request $req): Response {
    try {
        $km = distance(from: point($req->query('from')), to: point($req->query('to')));
    } catch (NativeException $e) {
        // The kind is the function's own: cairo.Error{Kind: "out_of_range"} in Go.
        return Response::json(['error' => $e->kind], 422);
    }
    return Response::json(['km' => round($km, 1)]);
});

// /nearest?to=30.04,31.24 is answered from Go's copy of the stores.
$http->get('/nearest', function (Request $req): Response {
    try {
        ['lat' => $lat, 'lng' => $lng] = point($req->query('to'));
        $near = nearest($lat, $lng);
    } catch (NativeException $e) {
        return Response::json(['error' => $e->kind], $e->kind === 'not_ready' ? 503 : 422);
    }
    return Response::json(['store' => $near['store'], 'km' => round($near['km'], 1)]);
});

// /near/30.04,31.24 is /nearest answered by Go alone.
$http->get('/near/{point}', new GoRoute('geo.near'));

// /geocode?q=Cairo waits for the geocoder in Go. The request's deadline and
// a client that leaves end the call there, and PHP gets the context's
// exception, which the server answers as it does for any other wait.
$http->get('/geocode', function (Request $req): Response {
    try {
        return Response::json(geocode(q: $req->query('q') ?? ''));
    } catch (NativeException $e) {
        $status = match ($e->kind) {
            'not_found' => 404,
            'invalid' => 422,
            default => 502,
        };
        return Response::json(['error' => $e->kind], $status);
    }
});

$http->serve();
