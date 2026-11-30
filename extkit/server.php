<?php

// Which level does an extension take? One PHP thread. /own?k=KIND&n=N runs N
// fibers, each with a connection of its own, each asking one slow question;
// /shared gives them one connection. The answer line says how long all of
// it took, how long the thread stood still, and whether each fiber got its
// own answer. LV is off, turns or concurrent; EXT the entries to list.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\all;
use function Cairo\async;
use function Cairo\await;

$app = (new App())->threads(1);
$level = getenv('LV') ?: 'off';
if ($level !== 'off') {
    $app->nonBlocking(explode(',', (string) getenv('EXT')), concurrent: $level === 'concurrent');
}

/** @var array<string, array{0: callable(): mixed, 1: callable(mixed, int): string}> connect, ask: fiber $i must get "v$i" */
$kinds = [
    'memcached' => [
        function () {
            $c = new Memcached();
            $c->addServer('slow', 11311);
            return $c;
        },
        function (Memcached $c, int $i): string {
            $got = $c->get("k$i");
            return $got === false ? 'failed: ' . $c->getResultMessage() : (string) $got;
        },
    ],
    'redis' => [
        function () {
            $c = new Redis();
            $c->connect('slow', 6479, 10.0);
            return $c;
        },
        fn (Redis $c, int $i): string => (string) $c->get("k$i"),
    ],
    'mongodb' => [
        fn () => new MongoDB\Driver\Manager(
            'mongodb://slow:27117/?directConnection=true&serverSelectionTimeoutMS=10000',
            [],
            ['disableClientPersistence' => true],
        ),
        function (MongoDB\Driver\Manager $c, int $i): string {
            foreach ($c->executeQuery('kit.t', new MongoDB\Driver\Query(['_id' => $i])) as $doc) {
                return (string) $doc->v;
            }
            return 'nothing';
        },
    ],
    'amqp' => [
        function () {
            $c = new AMQPConnection([
                'host' => 'slow', 'port' => 5772, 'login' => 'kit', 'password' => 'kit',
                'read_timeout' => 20, 'write_timeout' => 20, 'connect_timeout' => 20,
            ]);
            $c->connect();
            return $c;
        },
        function (AMQPConnection $c, int $i): string {
            $channel = new AMQPChannel($c);
            $queue = new AMQPQueue($channel);
            $queue->setName("q$i");
            $message = $queue->get();   // not acknowledged: closing the channel puts it back
            $body = $message instanceof AMQPEnvelope ? $message->getBody() : 'nothing';
            $channel->close();
            return $body;
        },
    ],
    'ssh2' => [
        function () {
            $c = ssh2_connect('sshd', 22);
            ssh2_auth_password($c, 'kit', 'kit');
            return $c;
        },
        function ($c, int $i): string {
            $stream = ssh2_exec($c, "sleep 0.3; echo v$i");
            stream_set_blocking($stream, true);
            $out = stream_get_contents($stream);
            fclose($stream);
            return trim((string) $out);
        },
    ],
    'gearman' => [
        function () {
            $c = new GearmanClient();
            $c->addServer('slow', 4830);
            $c->setTimeout(20000);
            return $c;
        },
        fn (GearmanClient $c, int $i): string => (string) $c->doNormal('echo', "v$i"),
    ],
    // No broker: consume() only waits its 300 ms, on librdkafka's own threads.
    'kafka' => [
        function () {
            $conf = new RdKafka\Conf();
            $conf->set('bootstrap.servers', '127.0.0.1:1');
            $conf->set('log_level', '0');
            $consumer = new RdKafka\Consumer($conf);
            return [$consumer, $consumer->newQueue()];
        },
        function (array $c, int $i): string {
            $c[1]->consume(300);
            return "v$i";
        },
    ],
];

/** Runs $work with a fiber aside that measures how long the thread stood still. */
$timed = function (callable $work): Response {
    $stall = 0.0;
    $stop = false;
    $tick = async(function () use (&$stall, &$stop): void {
        $last = hrtime(true);
        while (!$stop) {
            \Cairo\sleep(0.005);
            $now = hrtime(true);
            $stall = max($stall, ($now - $last) / 1e6 - 5);
            $last = $now;
        }
    });
    \Cairo\sleep(0.02);
    $start = hrtime(true);
    $result = $work();
    $ms = (hrtime(true) - $start) / 1e6;
    $stop = true;
    await($tick);
    return Response::text(sprintf("%6.0f ms  stalled %5.0f ms  %s\n", $ms, $stall, $result));
};

/** @param list<string> $got */
$verdict = function (array $got): string {
    $wrong = [];
    foreach ($got as $n => $answer) {
        if ($answer !== 'v' . ($n + 1)) {
            $wrong[] = ($n + 1) . '=' . substr(str_replace("\n", ' ', $answer), 0, 90);
        }
    }
    return $wrong === [] ? 'all ' . count($got) . ' right' : count($wrong) . ' WRONG: ' . implode(' | ', array_slice($wrong, 0, 4));
};

$ask = function (callable $one, callable $connect, int $i, mixed $conn = null): string {
    try {
        return $one($conn ?? $connect(), $i);
    } catch (Throwable $e) {
        return 'THROWS ' . $e::class . ': ' . $e->getMessage();
    }
};

$http = $app->http(':8093');
$http->get('/ping', fn (): Response => Response::text('pong'));
$http->get('/own', function (Request $req) use ($kinds, $timed, $verdict, $ask): Response {
    [$connect, $one] = $kinds[(string) $req->query('k')];
    $n = (int) ($req->query('n') ?? 5);
    return $timed(function () use ($connect, $one, $n, $verdict, $ask): string {
        $tasks = array_map(fn (int $i) => async(fn (): string => $ask($one, $connect, $i)), range(1, $n));
        return $verdict(await(all($tasks)));
    });
});
$http->get('/shared', function (Request $req) use ($kinds, $timed, $verdict, $ask): Response {
    [$connect, $one] = $kinds[(string) $req->query('k')];
    $n = (int) ($req->query('n') ?? 5);
    $conn = $connect();
    return $timed(function () use ($conn, $connect, $one, $n, $verdict, $ask): string {
        $tasks = array_map(fn (int $i) => async(fn (): string => $ask($one, $connect, $i, $conn)), range(1, $n));
        $first = $verdict(await(all($tasks)));
        // The connection afterwards: does the next question get its own answer?
        return $first . '; then alone: ' . $verdict([$ask($one, $connect, 1, $conn)]);
    });
});

return $app;
