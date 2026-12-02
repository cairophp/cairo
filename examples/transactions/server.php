<?php

// A PDO transaction ends with the request that began it. A connection can
// outlive its request here (the booted app of a framework keeps it, a
// static does), and under PHP-FPM it could not: so a transaction that a
// request left open, because its code threw past the commit or was stopped
// at its deadline, is rolled back when the request ends, and the next
// request's writes do not go into it. A rollBack() on the way out of a
// request that was canceled or is past its deadline still reaches the
// database.
//
//     cairo serve server.php
//     curl -i 'localhost:8080/forgot?db=sqlite'
//     curl 'localhost:8080/state?db=sqlite'     # not in a transaction, no rows

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Middleware;

use function Cairo\sleep;

/** What this thread keeps from one request to the next, as a framework's booted app keeps its connections. */
final class Kept
{
    /** @var array<string, PDO> by database */
    public static array $pdo = [];
    /** @var array<string, string> how the rollBack() of a request whose client left went, by database */
    public static array $rollback = [];
    /** @var array<string, string> how far the hand-over of the connection has come, by database */
    public static array $handover = [];
}

/** The kept connection for db: sqlite (in memory), or mysql or pgsql from the environment the tests use. */
function kept(string $db): PDO
{
    return Kept::$pdo[$db] ??= match ($db) {
        'sqlite' => notes(new PDO('sqlite::memory:', null, null, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION])),
        'mysql', 'pgsql' => new PDO(
            (string) getenv('CAIRO_TEST_' . strtoupper($db)),
            (string) getenv('CAIRO_TEST_' . strtoupper($db) . '_USER'),
            (string) getenv('CAIRO_TEST_' . strtoupper($db) . '_PASSWORD'),
            [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION],
        ),
        default => throw new InvalidArgumentException('db is sqlite, mysql or pgsql'),
    };
}

function notes(PDO $pdo): PDO
{
    $pdo->exec('CREATE TABLE notes (note TEXT)');
    return $pdo;
}

/** Begins a transaction on the kept connection, with a write where there is a table for one. */
function begin(string $db, string $note): PDO
{
    $pdo = kept($db);
    $pdo->beginTransaction();
    if ($db === 'sqlite') {
        $pdo->prepare('INSERT INTO notes VALUES (?)')->execute([$note]);
    }
    return $pdo;
}

$app = (new App())->concurrency(getenv('CAIRO_CONCURRENCY') ?: 'fibers');
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080')
    ->use(Middleware::timeout((float) (getenv('CAIRO_TIMEOUT') ?: 0.5)));

// The code throws between beginTransaction() and commit(), and nothing
// rolls back.
$http->get('/forgot', function (Request $req): Response {
    begin((string) $req->query('db'), 'forgot');
    throw new RuntimeException('failed before the commit');
});

// The request passes its deadline inside the transaction.
$http->get('/overdue', function (Request $req): Response {
    begin((string) $req->query('db'), 'overdue');
    sleep(30);
    return Response::text("slept\n");
});

// The client leaves while the transaction is open, and the code rolls back
// on its way out, under a context that has ended.
$http->get('/left', function (Request $req): Response {
    $db = (string) $req->query('db');
    $pdo = begin($db, 'left');
    try {
        sleep(30);
    } catch (Context\ContextException $e) {
        try {
            Kept::$rollback[$db] = $pdo->rollBack() ? 'rolled back' : 'refused';
        } catch (Throwable $failed) {
            Kept::$rollback[$db] = $failed::class;
        }
        throw $e;
    }
    return Response::text("slept\n");
});

// How that rollBack() went, once it has run. This does not ask the
// connection, which that request may still be using.
$http->get('/left/rollback', fn (Request $req): Response => Response::text(Kept::$rollback[(string) $req->query('db')] ?? ''));

$http->get('/commit', function (Request $req): Response {
    begin((string) $req->query('db'), 'committed')->commit();
    return Response::text("committed\n");
});

// A connection that is another request's before the one that used it has
// ended, as a pool's is once it is back: this request commits and waits on,
// and /taken begins a transaction of its own on the connection, which the
// end of this request must leave alone.
$http->get('/handover', function (Request $req): Response {
    $db = (string) $req->query('db');
    begin($db, 'handed over')->commit();
    Kept::$handover[$db] = 'handed over';
    while (Kept::$handover[$db] !== 'taken') {
        sleep(0.005);
    }
    return Response::text("handed over\n");
});

$http->get('/taken', function (Request $req): Response {
    $db = (string) $req->query('db');
    while ((Kept::$handover[$db] ?? '') !== 'handed over') {
        sleep(0.005);
    }
    $pdo = begin($db, 'taken');
    Kept::$handover[$db] = 'taken';
    sleep(0.2);   // the request of /handover ends meanwhile
    $pdo->commit();
    return Response::text("committed\n");
});

// The kept connection as the next request finds it.
$http->get('/state', function (Request $req): Response {
    $db = (string) $req->query('db');
    $pdo = kept($db);
    $one = static fn (string $sql): int => (int) $pdo->query($sql)->fetchColumn();
    return Response::json([
        'in_transaction' => $pdo->inTransaction(),
        'rows' => $db === 'sqlite' ? $one('SELECT COUNT(*) FROM notes') : null,
        'connection' => match ($db) {
            'mysql' => $one('SELECT CONNECTION_ID()'),
            'pgsql' => $one('SELECT pg_backend_pid()'),
            default => 0,
        },
    ]);
});

return $app;
