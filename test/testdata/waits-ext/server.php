<?php

// The waits of an extension that the app lists, which no function of PHP's
// own makes: the functions are those of waits.c beside this file.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Context\DeadlineExceeded;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;

// Linked before the thread takes its list: it makes its objects as its
// parent did then.
final class Parting extends WaitsFarewell
{
}

/** An object in a cycle, whose destructor calls the extension when PHP's collector frees it. */
final class CollectedCall
{
    private self $cycle;

    public static string $said = '';

    public function __construct()
    {
        $this->cycle = $this;
    }

    public function __destruct()
    {
        try {
            waits_epoll(20);
            self::$said = 'waited';
        } catch (Throwable $e) {
            self::$said = $e::class;
        }
    }
}

$app = new App();
// CAIRO_NB_LIST=pdo:waits lists the extension's PDO driver alone: the class
// of PDO::connect()'s objects is the extension's, and would be under its
// entry.
$app->nonBlocking(
    [getenv('CAIRO_NB_LIST') ?: 'waits'],
    concurrent: getenv('CAIRO_NB_LEVEL') === 'concurrent',
    max: (int) getenv('CAIRO_NB_MAX'),
    perConnection: getenv('CAIRO_NB_LEVEL') === 'connection',
);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ping', fn (): Response => Response::text('pong'));

// A record lock on ?file=, which another process may hold one on, waited
// for ?within= seconds at most: fcntl()'s, or with ?lockf=1 lockf()'s.
$http->get('/lock', function (Request $req, Context $ctx): Response {
    $file = fopen((string) $req->query('file'), 'r+');
    $lockf = $req->query('lockf') === '1';
    $start = hrtime(true);
    try {
        $errno = $ctx->withTimeout((float) ($req->query('within') ?? '5'))->run(static fn (): int => waits_record_lock($file, $lockf));
    } catch (DeadlineExceeded) {
        $errno = 'deadline';
    }
    return Response::json(['errno' => $errno, 'waited' => (hrtime(true) - $start) / 1e9]);
});

// An epoll of the extension's own, which has an event after ?ms=.
$http->get('/epoll', function (Request $req): Response {
    $start = hrtime(true);
    $events = waits_epoll((int) $req->query('ms'));
    return Response::json(['events' => $events, 'waited' => (hrtime(true) - $start) / 1e9]);
});

// A destructor that the collector runs calls the extension while a task is
// inside it.
$http->get('/collected', function (): Response {
    $inside = async(static fn (): int => waits_epoll(200));
    new CollectedCall();
    gc_collect_cycles();
    await($inside);
    return Response::text(CollectedCall::$said);
});

// ?n= fibers that are each inside the extension for ?ms=.
$http->get('/inside', function (Request $req): Response {
    $ms = (int) $req->query('ms');
    $start = hrtime(true);
    $tasks = [];
    for ($i = (int) $req->query('n'); $i > 0; $i--) {
        $tasks[] = async(static fn (): int => waits_epoll($ms));
    }
    array_map(await(...), $tasks);
    return Response::json(['took' => (hrtime(true) - $start) / 1e9]);
});

// A fiber waits inside the extension for the connection to ?addr=, for
// 0.5 s at most, and this one closes that connection under it after 0.1 s.
$http->get('/closed', function (Request $req): Response {
    $connection = stream_socket_client('tcp://' . $req->query('addr'));
    $start = hrtime(true);
    $waiter = async(static fn (): int => waits_poll($connection, 500));
    Cairo\sleep(0.1);
    fclose($connection);
    $closed = (hrtime(true) - $start) / 1e9;
    return Response::json(['poll' => await($waiter), 'closed' => $closed, 'took' => (hrtime(true) - $start) / 1e9]);
});

// A connection to ?addr= that goes, and says its goodbye, while a task of
// the same request waits on its descriptor: two fibers on one connection,
// which the server reports and refuses the second of. ?from= says where the
// last reference goes: `function` in this handler, `file` in the top-level
// code of a file.
$http->get('/farewell/shared', function (Request $req): Response {
    [$ip, $port] = explode(':', (string) $req->query('addr'));
    $connection = new WaitsFarewell($ip, (int) $port);
    $fd = $connection->fd();
    $beside = async(static fn (): int => waits_poll_fd($fd, 300));
    Cairo\sleep(0.05);
    $refused = null;
    try {
        if ($req->query('from') === 'file') {
            $GLOBALS['parting'] = $connection;
            unset($connection);
            require __DIR__ . '/part.inc';
        } else {
            unset($connection);
        }
    } catch (RuntimeException $e) {
        $refused = $e->getMessage();
    }
    return Response::json(['refused' => $refused, 'beside' => await($beside)]);
});

// ?n= fibers that each connect to ?addr= and let the connection go, which
// says goodbye and waits for the server's answer: at the end of the
// function, or with ?thrown=1 while it unwinds. ?sub=1: of a class of the
// app that extends the extension's.
$http->get('/farewell', function (Request $req): Response {
    [$ip, $port] = explode(':', (string) $req->query('addr'));
    $class = $req->query('sub') === '1' ? Parting::class : WaitsFarewell::class;
    $thrown = $req->query('thrown') === '1';
    $leave = static function () use ($class, $ip, $port, $thrown): void {
        $connection = new $class($ip, (int) $port);
        if ($thrown) {
            throw new RuntimeException('left');
        }
    };
    $start = hrtime(true);
    $tasks = [];
    for ($i = (int) $req->query('n'); $i > 0; $i--) {
        $tasks[] = async($leave);
    }
    $left = 0;
    foreach ($tasks as $task) {
        try {
            await($task);
        } catch (RuntimeException) {
            $left++;
        }
    }
    return Response::json(['took' => (hrtime(true) - $start) / 1e9, 'thrown' => $left]);
});

// ?n= fibers that each ask on the connection of a link to ?addr=: one of
// its own, or with ?shared=1 the ONE link of them all. ?through= says
// through what: an object the link made (part), one constructed from it
// (new), the link itself (link), or by turns a part and the link (mixed).
$http->get('/parts', function (Request $req): Response {
    [$ip, $port] = explode(':', (string) $req->query('addr'));
    $through = (string) $req->query('through');
    $shared = $req->query('shared') === '1' ? new WaitsLink($ip, (int) $port) : null;
    $start = hrtime(true);
    $tasks = [];
    for ($i = 1; $i <= (int) $req->query('n'); $i++) {
        $tasks[] = async(static function () use ($shared, $through, $ip, $port, $i): string|false {
            $link = $shared ?? new WaitsLink($ip, (int) $port);
            $asks = match (true) {
                $through === 'new' => new WaitsPart($link),
                $through === 'link', $through === 'mixed' && $i % 2 === 0 => $link,
                default => $link->part(),
            };
            return $asks->ask('q' . $i);
        });
    }
    $answers = array_map(await(...), $tasks);
    return Response::json(['took' => (hrtime(true) - $start) / 1e9, 'answers' => $answers]);
});

// A fiber waits for a semaphore (?what=sem), for a message (?what=receive)
// or for room in a queue that is full (?what=send), and this one gives it
// that after 0.3 s.
$http->get('/sysv', function (Request $req): Response {
    $what = (string) $req->query('what');
    $queue = $what !== 'sem';
    $id = waits_ipc_new($queue);
    if ($id < 0) {
        return Response::json(['errno' => -$id]);
    }
    try {
        if ($what === 'send') {
            while (waits_msg_send($id, 1024, false) === 0) {
                // until the queue is full
            }
        }
        $start = hrtime(true);
        $waiter = async(static fn (): int => match ($what) {
            'sem' => waits_sem_add($id, -1),
            'receive' => waits_msg_receive($id),
            default => waits_msg_send($id, 1024, true),
        });
        Cairo\sleep(0.3);
        $gave = match ($what) {
            'sem' => waits_sem_add($id, 1),
            'receive' => waits_msg_send($id, 5, true),
            default => waits_msg_receive($id),
        };
        return Response::json(['got' => await($waiter), 'gave' => $gave, 'waited' => (hrtime(true) - $start) / 1e9]);
    } finally {
        waits_ipc_remove($id, $queue);
    }
});

// ?n= fibers that each connect to ?addr= with the extension's PDO driver
// and let the connection go, which says goodbye and waits for the server's
// answer. ?statement=1: each prepares a statement first, which says its own
// when it goes. ?connect=1: through PDO::connect() (PHP 8.4), which makes
// an object of the driver's own class.
$http->get('/pdo', function (Request $req): Response {
    $dsn = 'waits:' . $req->query('addr');
    $statement = $req->query('statement') === '1';
    $connect = $req->query('connect') === '1' && method_exists(PDO::class, 'connect');
    $leave = static function () use ($dsn, $statement, $connect): void {
        $pdo = $connect ? PDO::connect($dsn) : new PDO($dsn);
        if ($statement) {
            $pdo->prepare('select 1');
        }
    };
    $start = hrtime(true);
    $tasks = [];
    for ($i = (int) $req->query('n'); $i > 0; $i--) {
        $tasks[] = async($leave);
    }
    array_map(await(...), $tasks);
    return Response::json(['took' => (hrtime(true) - $start) / 1e9]);
});

// ?n= fibers that each open a stream of the extension's own to ?addr= and
// ask over it with PHP's stream functions for an answer after ?after=
// seconds.
$http->get('/stream', function (Request $req): Response {
    [$ip, $port] = explode(':', (string) $req->query('addr'));
    $after = (string) $req->query('after');
    $start = hrtime(true);
    $tasks = [];
    for ($i = (int) $req->query('n'); $i > 0; $i--) {
        $tasks[] = async(static function () use ($ip, $port, $after): string {
            $stream = waits_open($ip, (int) $port);
            fwrite($stream, $after . "\n");
            $answer = fgets($stream);
            fclose($stream);
            return trim((string) $answer);
        });
    }
    $answers = array_map(await(...), $tasks);
    return Response::json(['took' => (hrtime(true) - $start) / 1e9, 'answers' => $answers]);
});

return $app;
