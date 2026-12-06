<?php

// Native functions: Go code that is compiled into the binary and called
// from PHP by name with Native::call(). geo/geo.go has the two of this
// example: geo.distance only computes, so it is a quick function and runs
// on the PHP thread that calls it, and geo.geocode asks a service, so it
// runs in Go while its fiber is suspended and the thread serves the other
// requests. `cairo funcs` lists what a binary has.
//
// A binary has these two when it is built with the tag `examplefuncs`
// (cmd/cairo/examplefuncs.go imports the package).

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Middleware;
use Cairo\Native;
use Cairo\NativeException;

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

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080')
    ->use(Middleware::timeout((float) (getenv('CAIRO_TIMEOUT') ?: 5)));

// /distance?from=30.04,31.24&to=31.20,29.92
$http->get('/distance', function (Request $req): Response {
    try {
        $km = Native::call('geo.distance', ['from' => point($req->query('from')), 'to' => point($req->query('to'))]);
    } catch (NativeException $e) {
        // The kind is the function's own: cairo.Error{Kind: "out_of_range"} in Go.
        return Response::json(['error' => $e->kind], 422);
    }
    return Response::json(['km' => round($km, 1)]);
});

// /geocode?q=Cairo waits for the geocoder in Go. The request's deadline and
// a client that leaves end the call there, and PHP gets the context's
// exception, which the server answers as it does for any other wait.
$http->get('/geocode', function (Request $req): Response {
    try {
        return Response::json(Native::call('geo.geocode', ['q' => $req->query('q') ?? '']));
    } catch (NativeException $e) {
        $status = match ($e->kind) {
            'not_found' => 404,
            'invalid' => 422,
            default => 502,
        };
        return Response::json(['error' => $e->kind], $status);
    }
});

return $app;
