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
//     cairo run server.php
//     curl -i 'localhost:8080/forgot?db=sqlite'
//     curl 'localhost:8080/state?db=sqlite'     # not in a transaction, no rows

declare(strict_types=1);

use Cairo\Config;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Middleware;
use Cairo\Pool;

use function Cairo\async;
use function Cairo\offload;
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
    /** @var array<string, string> how the transaction of a task that outlived its request went, by database */
    public static array $task = [];
    /** @var array<string, Pool> a pool of one connection, by database */
    public static array $pool = [];
}

/** What an offload thread keeps from one job to the next: its jobs are those of every request. */
final class Job
{
    private static ?PDO $pdo = null;

    private static function pdo(): PDO
    {
        return self::$pdo ??= notes(new PDO('sqlite::memory:', null, null, [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION]));
    }

    /** Begins a transaction with a write and leaves it open. */
    public static function forgets(): string
    {
        self::pdo()->beginTransaction();
        self::pdo()->exec("INSERT INTO notes VALUES ('forgot')");
        return "began\n";
    }

    /** The kept connection as the next job finds it: whether it could begin a transaction of its own, and the rows. */
    public static function finds(): string
    {
        $began = self::pdo()->beginTransaction();
        $rows = (int) self::pdo()->query('SELECT COUNT(*) FROM notes')->fetchColumn();
        self::pdo()->commit();
        return json_encode(['began' => $began, 'rows' => $rows]) . "\n";
    }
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

/**
 * A connection of its own for db (mysql or pgsql), for a route that leaves
 * it in a state no later request should find.
 */
function own(string $db): PDO
{
    return new PDO(
        (string) getenv('CAIRO_TEST_' . strtoupper($db)),
        (string) getenv('CAIRO_TEST_' . strtoupper($db) . '_USER'),
        (string) getenv('CAIRO_TEST_' . strtoupper($db) . '_PASSWORD'),
        [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION],
    );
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

Config::concurrency(getenv('CAIRO_CONCURRENCY') ?: 'fibers');
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');
$http->use(Middleware::timeout((float) (getenv('CAIRO_TIMEOUT') ?: 0.5)));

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

// A task that outlives its request, as one under withoutCancel() does: a
// transaction it begins is its own, and ends with the task. With forgets
// it leaves the transaction open.
$http->get('/outlives', function (Request $req, Context $ctx): Response {
    $db = (string) $req->query('db');
    $forgets = $req->query('forgets') !== null;
    Kept::$task[$db] = '';
    async(static fn () => $ctx->withoutCancel(5)->run(static function () use ($db, $forgets): void {
        try {
            sleep(0.05);   // the request has ended by now
            $pdo = begin($db, 'outlived');
            sleep(0.01);
            if (!$pdo->inTransaction()) {
                Kept::$task[$db] = 'its transaction was gone';
            } elseif ($forgets) {
                Kept::$task[$db] = 'forgot';
            } else {
                Kept::$task[$db] = $pdo->commit() ? 'committed' : 'refused';
            }
        } catch (Throwable $e) {
            Kept::$task[$db] = $e::class . ': ' . $e->getMessage();
        }
    }));
    return Response::text("answered\n");
});

// A task that the request starts and does not wait for, which begins its
// transaction while the request runs and commits after the request has
// ended: the request's end leaves the task's transaction to the task. The
// task computes in between, and a time slice lets the request end (a wait
// would end with the request's context).
$http->get('/task-in-flight', function (Request $req): Response {
    $db = (string) $req->query('db');
    Kept::$task[$db] = '';
    async(static function () use ($db): void {
        try {
            $pdo = begin($db, 'in flight');
            for ($until = hrtime(true) + 60_000_000; hrtime(true) < $until;) {
            }
            Kept::$task[$db] = $pdo->inTransaction() && $pdo->commit() ? 'committed' : 'its transaction was gone';
        } catch (Throwable $e) {
            Kept::$task[$db] = $e::class . ': ' . $e->getMessage();
        }
    });
    return Response::text("answered\n");
});

// The request begins a transaction on a connection of its own, and a task of
// it waits there on a query while the request ends: the request's end does
// not roll back inside the task's wait, and says why in the log.
$http->get('/rollback-while-a-task-waits', function (Request $req): Response {
    $pdo = own((string) $req->query('db'));
    $pdo->beginTransaction();
    async(static function () use ($pdo): void {
        try {
            $pdo->query('SELECT pg_sleep(0.5)')->fetchAll();
        } catch (Throwable) {
            // canceled with its request
        }
    });
    sleep(0.1);
    return Response::text("answered\n");
});

$http->get('/outlives/said', fn (Request $req): Response => Response::text(Kept::$task[(string) $req->query('db')] ?? ''));

// An offload job that leaves a transaction open on a connection its thread
// keeps, and the next job on that thread.
$http->get('/job/forgets', fn (): Response => Response::text((string) offload([Job::class, 'forgets'])));
$http->get('/job/finds', fn (): Response => Response::text((string) offload([Job::class, 'finds'])));

// A pool's connection whose transaction was begun with beginTransaction()
// and ended with SQL, which nobody sees end: once the connection is back in
// the pool it is not this request's any more, and the transaction that
// /pool/next begins on it with SQL must outlive the end of this request.
$pooled = static fn (string $db): Pool => Kept::$pool[$db] ??= new Pool(static fn (): PDO => new PDO(
    (string) getenv('CAIRO_TEST_' . strtoupper($db)),
    (string) getenv('CAIRO_TEST_' . strtoupper($db) . '_USER'),
    (string) getenv('CAIRO_TEST_' . strtoupper($db) . '_PASSWORD'),
    [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION],
), max: 1);

$http->get('/pool/first', function (Request $req) use ($pooled): Response {
    $db = (string) $req->query('db');
    $pooled($db)->with(static function (PDO $pdo): void {
        $pdo->beginTransaction();
        $pdo->exec('COMMIT');
    });
    Kept::$handover[$db] = 'pool: handed over';
    while (Kept::$handover[$db] !== 'pool: taken') {
        sleep(0.005);
    }
    return Response::text("handed over\n");
});

$http->get('/pool/next', function (Request $req) use ($pooled): Response {
    $db = (string) $req->query('db');
    while ((Kept::$handover[$db] ?? '') !== 'pool: handed over') {
        sleep(0.005);
    }
    return Response::json($pooled($db)->with(static function (PDO $pdo) use ($db): array {
        $pdo->exec($db === 'mysql' ? 'START TRANSACTION' : 'BEGIN');
        Kept::$handover[$db] = 'pool: taken';
        sleep(0.2);   // the request of /pool/first ends meanwhile
        $still = $pdo->inTransaction();
        $pdo->exec('COMMIT');
        return ['in_transaction' => $still];
    }));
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

$http->serve();
