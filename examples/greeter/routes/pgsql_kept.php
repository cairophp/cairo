<?php

// Statements that PostgreSQL keeps prepared for a connection: a connection
// made with the option 'cairo.keep_statements' prepares a statement once,
// at its fifth use, and runs it by name from then on, still in one round
// trip. Each route here says what the server holds for its connection.

declare(strict_types=1);

use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

return function ($http): void {
    $connect = static function (array $options = ['cairo.keep_statements' => true]): PDO {
        return new PDO(
            (string) getenv('CAIRO_TEST_PGSQL'),
            (string) getenv('CAIRO_TEST_PGSQL_USER'),
            (string) getenv('CAIRO_TEST_PGSQL_PASSWORD'),
            $options + [PDO::ATTR_ERRMODE => PDO::ERRMODE_EXCEPTION],
        );
    };
    // The statements of the routes begin with this, so that the question
    // about them, which is a statement too, is not one of them.
    $probe = 'SELECT /* kept */ ';
    $kept = static function (PDO $pdo): array {
        $st = $pdo->query("SELECT name FROM pg_prepared_statements WHERE statement LIKE 'SELECT /* kept */ %' ORDER BY name");
        return $st->fetchAll(PDO::FETCH_COLUMN);
    };
    $add = static function (PDO $pdo, int $times, string $sql) use ($probe): array {
        $answers = [];
        for ($i = 0; $i < $times; $i++) {
            $st = $pdo->prepare($probe . $sql);
            $st->execute([$i]);
            $answers[] = $st->fetchColumn();
        }
        return $answers;
    };

    // What the server holds after 4, 6 and 12 uses of one statement, with
    // the option and (?keep=0) without it.
    $http->get('/pgsql/kept', function (Request $req) use ($connect, $kept, $add): Response {
        $pdo = $req->query('keep') === '0' ? $connect([]) : $connect();
        $answers = $add($pdo, 4, 'CAST(? AS integer) + 100');
        $after4 = count($kept($pdo));
        $answers = array_merge($answers, $add($pdo, 2, 'CAST(? AS integer) + 100'));
        $after6 = $kept($pdo);
        $answers = array_merge($answers, $add($pdo, 6, 'CAST(? AS integer) + 100'));
        $other = $connect();
        $add($other, 6, 'CAST(? AS integer) + 100');
        return Response::json([
            'answers' => $answers,
            'after4' => $after4,
            'after6' => count($after6),
            'after12' => count($kept($pdo)),
            'named' => $after6 !== [] && preg_match('/^cairo_[0-9a-f]{16}_[0-9a-f]+$/', $after6[0]) === 1,
            'own_names' => $after6 !== [] && $kept($other) !== $after6,
        ]);
    });

    // What can take a kept statement away, and what its caller sees then.
    $http->get('/pgsql/kept/lost', function (Request $req) use ($connect, $kept, $add, $probe): Response {
        $pdo = $connect();
        $out = [];
        switch ($req->query('how')) {
            case 'deallocate':
                // The session's statements go, as behind a pooler that
                // gives the connection another server.
                $add($pdo, 6, 'CAST(? AS integer) + 1');
                $pdo->exec('DEALLOCATE ALL');
                $out['answers'] = $add($pdo, 1, 'CAST(? AS integer) + 1');
                $out['kept'] = count($kept($pdo));
                $add($pdo, 5, 'CAST(? AS integer) + 1');
                $out['kept_again'] = count($kept($pdo));
                break;
            case 'thrice':
                // A connection that loses them again and again keeps none.
                for ($i = 0; $i < 3; $i++) {
                    $add($pdo, 6, 'CAST(? AS integer) + 1');
                    $pdo->exec('DEALLOCATE ALL');
                    $out['answers'][] = $add($pdo, 1, 'CAST(? AS integer) + 1')[0];
                }
                $add($pdo, 12, 'CAST(? AS integer) + 1');
                $out['kept'] = count($kept($pdo));
                break;
            case 'columns':
                // A migration gives the statement's result another shape.
                $pdo->exec('CREATE TEMP TABLE kept_shape (a integer)');
                $pdo->exec('INSERT INTO kept_shape VALUES (7)');
                $add($pdo, 6, '* FROM kept_shape WHERE a > ?');
                $pdo->exec('ALTER TABLE kept_shape ADD COLUMN b integer DEFAULT 9');
                $st = $pdo->prepare($probe . '* FROM kept_shape WHERE a > ?');
                $st->execute([0]);
                $out['row'] = $st->fetch(PDO::FETCH_ASSOC);
                $out['kept'] = count($kept($pdo));
                break;
            case 'transaction':
                // Inside a transaction nothing is run by a kept name: the
                // server's refusal would end the transaction.
                $add($pdo, 6, 'CAST(? AS integer) + 1');
                $pdo->beginTransaction();
                $pdo->exec('DEALLOCATE ALL');
                $out['inside'] = $add($pdo, 1, 'CAST(? AS integer) + 1');
                $out['in_transaction'] = $pdo->inTransaction();
                $pdo->commit();
                $out['answers'] = $add($pdo, 1, 'CAST(? AS integer) + 1');
                break;
            case 'error':
                // An error of the statement's own is its caller's, and the
                // statement ran once: a sequence does not take a number
                // back.
                $pdo->exec('CREATE TEMP SEQUENCE kept_runs');
                $pdo->exec('CREATE FUNCTION pg_temp.kept_fail(n integer) RETURNS integer LANGUAGE plpgsql AS $$ '
                    . "BEGIN PERFORM nextval('kept_runs'); IF n = 5 THEN RAISE EXCEPTION 'five' USING ERRCODE = '0A000'; END IF; RETURN n; END $$");
                try {
                    $add($pdo, 6, 'pg_temp.kept_fail(CAST(? AS integer))');
                } catch (PDOException $e) {
                    $out['error'] = $e->getCode();
                }
                $out['runs'] = (int) $pdo->query('SELECT last_value FROM kept_runs')->fetchColumn();
                $out['kept'] = count($kept($pdo));
                break;
        }
        return Response::json($out);
    });

    // The bounds: a connection keeps 256 statements, and none that is long.
    $http->get('/pgsql/kept/bounds', function () use ($connect, $kept, $add): Response {
        $pdo = $connect();
        for ($n = 0; $n < 300; $n++) {
            $add($pdo, 5, "CAST(? AS integer) + $n");
        }
        $many = count($kept($pdo));
        $first = $add($pdo, 1, 'CAST(? AS integer) + 0');
        $long = $connect();
        $add($long, 6, 'CAST(? AS integer) /* ' . str_repeat('x', 17000) . ' */');
        return Response::json(['kept' => $many, 'first' => $first, 'long' => count($kept($long))]);
    });

    // A persistent connection is asked again by each PDO that takes it:
    // one that does not ask has the server let go of what it held.
    $http->get('/pgsql/kept/persistent', function () use ($connect, $kept, $add): Response {
        $pdo = $connect(['cairo.keep_statements' => true, PDO::ATTR_PERSISTENT => true]);
        $add($pdo, 6, 'CAST(? AS integer) + 1');
        $out = ['kept' => count($kept($pdo)), 'backend' => $pdo->query('SELECT pg_backend_pid()')->fetchColumn()];
        $pdo = null;
        $pdo = $connect([PDO::ATTR_PERSISTENT => true]);
        $out['same'] = $pdo->query('SELECT pg_backend_pid()')->fetchColumn() === $out['backend'];
        $out['kept_after'] = count($kept($pdo));
        $add($pdo, 6, 'CAST(? AS integer) + 1');
        $out['kept_unasked'] = count($kept($pdo));
        unset($out['backend']);
        return Response::json($out);
    });

    // A kept statement waits for the server on its fiber, as any other.
    $http->get('/pgsql/kept/sleep', function (Request $req) use ($connect, $kept, $probe): Response {
        $pdo = $connect();
        $st = $pdo->prepare($probe . '42 FROM pg_sleep(CAST(? AS double precision))');
        for ($i = 0; $i < 5; $i++) {
            $st->execute([0]);
        }
        $st->execute([(float) ($req->query('seconds') ?? 1)]);
        return Response::json(['answer' => $st->fetchColumn(), 'kept' => count($kept($pdo))]);
    });

    // A deadline that passes while a kept statement runs ends its wait as
    // it ends any other's: the connection is cut, so its next query fails.
    $http->get('/pgsql/kept/deadline', function () use ($connect, $probe): Response {
        $pdo = $connect();
        $st = $pdo->prepare($probe . "'old' FROM pg_sleep(CAST(? AS double precision))");
        for ($i = 0; $i < 5; $i++) {
            $st->execute([0]);
        }
        $start = hrtime(true);
        try {
            Context::current()->withTimeout(0.2)->run(static fn () => $st->execute([1]));
            $cut = 'none';
        } catch (Context\DeadlineExceeded) {
            $cut = 'deadline';
        }
        $took = (hrtime(true) - $start) / 1e9;
        try {
            $st->execute([0]);
            $next = 'answered';
        } catch (PDOException) {
            $next = 'failed';
        }
        return Response::json(['cut' => $cut, 'in_time' => $took < 0.5, 'next' => $next]);
    });
};
