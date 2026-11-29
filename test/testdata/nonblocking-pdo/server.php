<?php

// A PDO driver that the app lists, from its first call: the connect. The
// driver is pgsql with Cairo's own hook for libpq turned off, so that its
// waits are the list's alone, as those of a driver Cairo has no hook for
// (dblib, odbc, oci, firebird).

declare(strict_types=1);

use Cairo\App;
use Cairo\Hook;
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = new App();
$app->hooks(Hook::ALL & ~Hook::PGSQL);
$app->nonBlocking(['pdo:pgsql'], concurrent: getenv('CAIRO_NB_LEVEL') === 'concurrent');
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ping', fn (): Response => Response::text('pong'));

// Connects to ?addr=, a server that says nothing and hangs up: with
// new PDO(), or with ?static=1 PDO::connect() (PHP 8.4).
$http->get('/connect', function (Request $req): Response {
    [$host, $port] = explode(':', (string) $req->query('addr'));
    $dsn = "pgsql:host=$host;port=$port;dbname=cairo";
    $static = $req->query('static') === '1';
    if ($static && !method_exists(PDO::class, 'connect')) {
        return Response::json(['supported' => false]);
    }
    $start = hrtime(true);
    try {
        $static ? PDO::connect($dsn, 'cairo') : new PDO($dsn, 'cairo');
        $failed = false;
    } catch (PDOException) {
        $failed = true;
    }
    return Response::json(['supported' => true, 'failed' => $failed, 'waited' => (hrtime(true) - $start) / 1e9]);
});

return $app;
