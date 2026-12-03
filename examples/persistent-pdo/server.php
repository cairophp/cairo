<?php

// A persistent PDO connection (PDO::ATTR_PERSISTENT) in fiber mode. PHP has
// one for all requests of a thread, and here those requests run at the same
// time: a request gets the persistent connection while no other one holds
// it, and otherwise a connection of its own, which closes with its PDO.
//
//     CAIRO_TEST_PGSQL='pgsql:host=127.0.0.1;dbname=app' CAIRO_TEST_PGSQL_USER=app \
//     CAIRO_TEST_PGSQL_PASSWORD=secret cairo serve server.php
//     curl 'localhost:8080/connection?db=pgsql&sleep=0.1'

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\{all, async, await};

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

/** Opens a PDO for db (pgsql or mysql) from the environment the tests use. */
function connect(string $db): PDO
{
    $env = $db === 'mysql' ? 'CAIRO_TEST_MYSQL' : 'CAIRO_TEST_PGSQL';
    return new PDO((string) getenv($env), (string) getenv($env . '_USER'), (string) getenv($env . '_PASSWORD'), [
        PDO::ATTR_PERSISTENT => true,
        PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION,
    ]);
}

/**
 * The server's id for the connection, after a wait on the server, and from
 * when to when the request held it.
 *
 * @return array{id: int, persistent: bool, from: float, to: float}
 */
function connection(string $db, float $sleep): array
{
    $from = microtime(true);
    $pdo = connect($db);
    $sql = $db === 'mysql'
        ? 'SELECT CONNECTION_ID() FROM (SELECT SLEEP(?)) AS waited'
        : 'SELECT pg_backend_pid() FROM pg_sleep(?)';
    $st = $pdo->prepare($sql);
    $st->execute([$sleep]);
    $id = (int) $st->fetchColumn();
    $persistent = (bool) $pdo->getAttribute(PDO::ATTR_PERSISTENT);
    return ['id' => $id, 'persistent' => $persistent, 'from' => $from, 'to' => microtime(true)];
}

$http->get('/connection', function (Request $req): Response {
    return Response::json(connection((string) $req->query('db'), (float) $req->query('sleep')));
});

// Tasks of one request that each open the persistent connection at once.
$http->get('/tasks', function (Request $req): Response {
    $db = (string) $req->query('db');
    $tasks = [];
    for ($i = 0; $i < (int) $req->query('n'); $i++) {
        $tasks[] = async(fn (): array => connection($db, (float) $req->query('sleep')));
    }
    return Response::json(await(all($tasks)));
});

$http->get('/ping', fn (): Response => Response::text('pong'));

return $app;
