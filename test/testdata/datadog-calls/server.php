<?php

// For TestDatadogTraceForEachHandlerCall: the Datadog example, with routes
// that have Go call its handler datadog.who from goroutines of its own
// (probe.kick of test/probe/calls.go) and read back what each call returned.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Native;

$app = require __DIR__ . '/../../../examples/datadog/server.php';
assert($app instanceof App);

$http->get('/kick/{n}', fn (Request $req): Response => Response::json([
    'id' => Native::call('probe.kick', ['handler' => 'datadog.who', 'n' => (int) $req->param('n')]),
]));
$http->get('/kicked/{id}', fn (Request $req): Response => Response::json(
    Native::call('probe.kicked', ['id' => (int) $req->param('id')]),
));

return $app;
