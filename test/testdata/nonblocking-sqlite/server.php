<?php

// Connections to one SQLite file that wait for each other's lock, on one
// thread: ?with=pdo (the default) or sqlite3 is the extension.

declare(strict_types=1);

use Cairo\Config;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

use function Cairo\async;
use function Cairo\await;

$file = (string) getenv('CAIRO_TEST_SQLITE');
if (getenv('CAIRO_TEST_LISTED')) {
    Config::nonBlocking(['pdo:sqlite'], concurrent: true);
}

/** A connection that waits $seconds for a lock. */
$open = function (string $with, int $seconds = 5) use ($file): PDO|SQLite3 {
    if ($with === 'sqlite3') {
        $db = new SQLite3($file);
        $db->enableExceptions(true);
        $db->busyTimeout($seconds * 1000);
        return $db;
    }
    return new PDO("sqlite:$file", null, null, [PDO::ATTR_TIMEOUT => $seconds]);
};

/** A connection that waits a second and shares its cache with the others that do. */
$sharing = function (string $by) use ($file): PDO|SQLite3 {
    $shared = 0x20000;   // SQLITE_OPEN_SHAREDCACHE
    if ($by === 'class') {
        $db = new SQLite3($file, SQLITE3_OPEN_READWRITE | $shared);
        $db->enableExceptions(true);
        $db->busyTimeout(1000);
        return $db;
    }
    $options = [PDO::ATTR_TIMEOUT => 1];
    if ($by === 'flag') {
        $options[PDO::SQLITE_ATTR_OPEN_FLAGS] = PDO::SQLITE_OPEN_READWRITE | $shared;
    }
    $name = $by === 'flag' ? $file : ($by === 'attach' ? 'file::memory:' : "file:$file?cache=shared");
    $db = new PDO("sqlite:$name", null, null, $options);
    if ($by === 'attach') {
        $db->exec("attach 'file:$file?cache=shared' as other");
    }
    return $db;
};

$setup = new PDO("sqlite:$file");
$setup->exec('create table if not exists t (n text)');
unset($setup);

$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ping', fn (): Response => Response::text('pong'));

// Whether nobody has the lock.
$http->get('/free', function (Request $req) use ($open): Response {
    $db = $open('pdo', seconds: 0);
    try {
        $db->exec('begin immediate');
        $db->exec('rollback');
        return Response::text('free');
    } catch (PDOException) {
        return Response::text('taken');
    }
});

// Has the lock for ?ms=.
$http->get('/hold', function (Request $req) use ($open): Response {
    $db = $open((string) $req->query('with'));
    $db->exec('begin immediate');
    $db->exec("insert into t values ('held')");
    usleep((int) $req->query('ms') * 1000);
    $db->exec('commit');
    return Response::text('held');
});

// Writes a row, which waits for whoever has the lock. With ?beside=mysql a
// statement of a MySQL connection runs before it and after it.
$http->get('/write', function (Request $req) use ($open): Response {
    $db = $open((string) $req->query('with'));
    try {
        if ($req->query('beside') === 'mysql') {
            $mysql = new PDO((string) getenv('CAIRO_TEST_MYSQL'), (string) getenv('CAIRO_TEST_MYSQL_USER'), (string) getenv('CAIRO_TEST_MYSQL_PASSWORD'));
            $one = $mysql->prepare('SELECT 1');
            $one->execute();
            $one->fetchAll();
            $db->exec("insert into t values ('written')");
            $one->execute();
            return Response::text((int) $one->fetchColumn() === 1 ? 'written' : 'no row');
        }
        $db->exec("insert into t values ('written')");
        return Response::text('written');
    } catch (Exception $e) {
        return Response::text($e->getMessage());
    }
});

// The same on a connection with a shared cache.
$http->get('/sharing', function (Request $req) use ($sharing): Response {
    try {
        $sharing((string) $req->query('by'))->exec("insert into t values ('written')");
        return Response::text('written');
    } catch (Exception $e) {
        return Response::text($e->getMessage());
    }
});

// A write with a deadline of 200 ms. An extension that throws once its call
// has failed has the deadline's exception as the one before its own.
$http->get('/deadline', function (Request $req) use ($open): Response {
    $db = $open((string) $req->query('with'));
    try {
        Context::current()->withTimeout(0.2)->run(fn () => $db->exec("insert into t values ('late')"));
        return Response::text('written');
    } catch (Exception $e) {
        $ended = $e instanceof Context\DeadlineExceeded || $e->getPrevious() instanceof Context\DeadlineExceeded;
        return Response::text($ended ? 'deadline' : $e->getMessage());
    }
});

// Four tasks that share a connection, each with a row of its own.
$http->get('/shared', function (Request $req) use ($open): Response {
    $db = $open((string) $req->query('with'));
    $tasks = [];
    foreach (['a', 'b', 'c', 'd'] as $n) {
        $tasks[] = async(function () use ($db, $n): string {
            $db->exec("insert into t values ('$n')");
            $sql = "select n from t where n = '$n'";
            return $db instanceof PDO ? $db->query($sql)->fetchColumn() : $db->querySingle($sql);
        });
    }
    return Response::text(implode(' ', array_map(fn ($task) => await($task), $tasks)));
});

$http->serve();
