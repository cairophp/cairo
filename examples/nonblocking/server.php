<?php

// Waits that Cairo has no hook of its own for. Some suspend only their fiber
// with no line of the app: stream_select(), the pipes and the exit of a child
// process, a file lock that is held, mail(), a DNS record. So do the waits of
// the C extensions that are known to open their own sockets, once they are
// loaded: ext-sockets here, and ftp, ldap, memcached, amqp or mongodb the
// same way. Config::nonBlocking() lists any other extension, or gives one of
// those another level, and Config::blocking() takes one off the list.
//
// The levels: the fibers of a thread take turns in the extension, one inside
// at a time while every other request runs (what nonBlocking() gives an
// extension). With `perConnection: true` they take turns on each connection,
// so those on connections of their own wait together (what ext-sockets has
// with no line). With `concurrent: true` they are inside together whatever
// they call, and with `max:` as well no more than that many at once.

declare(strict_types=1);

use Cairo\Config;
use Cairo\Context;
use Cairo\Context\DeadlineExceeded;
use Cairo\Hook;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

use function Cairo\all;
use function Cairo\async;
use function Cairo\await;

// CAIRO_NB_LEVEL: nothing (ext-sockets as a loaded extension has it), a
// level of nonBlocking(), "off" (blocking()), or "unlisted" (no loaded
// extension is listed).
$level = getenv('CAIRO_NB_LEVEL') ?: 'loaded';
if ($level === 'off') {
    Config::blocking(['sockets']);
} elseif ($level === 'unlisted') {
    Config::hooks(Hook::ALL & ~Hook::LOADED);
} elseif ($level !== 'loaded') {
    Config::nonBlocking(
        ['sockets'],
        concurrent: $level === 'concurrent',
        max: (int) getenv('CAIRO_NB_MAX'),
        perConnection: $level === 'connection',
    );
}
if ($mode = getenv('CAIRO_CONCURRENCY')) {
    Config::concurrency($mode);
}
// With the extension off the list, this names the function that blocked.
Config::detectBlocking((float) (getenv('CAIRO_DETECT_BLOCKING') ?: 0));

$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ping', fn (): Response => Response::text('pong'));

// ---- on Cairo's own list: nothing to declare ----

// stream_select() on a socket that nobody writes to: one second.
$http->get('/select', function (): Response {
    [$mine, $theirs] = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0);
    $read = [$mine];
    $write = $except = null;
    return Response::json(['ready' => stream_select($read, $write, $except, 1), 'kept' => is_resource($theirs)]);
});

// The output of a command that takes ?secs= seconds.
$http->get('/exec', function (Request $req): Response {
    $secs = (float) ($req->query('secs') ?? '1');
    return Response::text((string) shell_exec(sprintf('sleep %.2F; echo done', $secs)));
});

// A command that nothing is read from, closed while it still runs for
// ?secs= seconds and then ends with ?exit=: pclose() waits for it, for
// ?within= seconds at most.
$http->get('/pclose', function (Request $req, Context $ctx): Response {
    $secs = (float) ($req->query('secs') ?? '1');
    $command = popen(sprintf('sleep %.2F; exit %d', $secs, (int) ($req->query('exit') ?? '0')), 'w');
    try {
        $exit = $ctx->withTimeout((float) ($req->query('within') ?? '5'))->run(static fn (): int => pclose($command));
    } catch (DeadlineExceeded) {
        $exit = 'deadline';
    }
    return Response::json(['exit' => $exit]);
});

// How many children this process has, the ones that have ended and that
// nobody waited for too.
$http->get('/children', function (): Response {
    $mine = sprintf('/^\) \S %d /', getmypid());
    $children = 0;
    foreach (glob('/proc/[0-9]*/stat') ?: [] as $stat) {
        // After the command's name: its state, then its parent.
        $children += preg_match($mine, (string) strrchr((string) @file_get_contents($stat), ')'));
    }
    return Response::json(['children' => $children]);
});

// mail() waits for the mail program of php.ini's sendmail_path.
$http->get('/mail', function (): Response {
    return Response::text(mail('nobody@example.com', 'Waiting', 'For the mail program.') ? 'sent' : 'failed');
});

// What the resolver says of this machine (names.php): its questions wait
// inside the C library.
$http->get('/names', fn (): Response => Response::json(require __DIR__ . '/names.php'));

// A megabyte written to a child that starts reading after half a second,
// and what the child counted.
$http->get('/pipe', function (): Response {
    $child = proc_open(['sh', '-c', 'sleep 0.5; wc -c'], [0 => ['pipe', 'r'], 1 => ['pipe', 'w']], $pipes);
    $written = fwrite($pipes[0], str_repeat('x', 1 << 20));
    fclose($pipes[0]);
    $counted = (int) stream_get_contents($pipes[1]);
    fclose($pipes[1]);
    return Response::json(['written' => $written, 'counted' => $counted, 'exit' => proc_close($child)]);
});

// A child that runs for ?secs= seconds, closed while it runs: proc_close()
// waits for it, for ?within= seconds at most.
$http->get('/proc-close', function (Request $req, Context $ctx): Response {
    $child = proc_open(['sleep', (string) (float) ($req->query('secs') ?? '1')], [], $pipes);
    try {
        $exit = $ctx->withTimeout((float) ($req->query('within') ?? '5'))->run(static fn (): int => proc_close($child));
    } catch (DeadlineExceeded) {
        $exit = 'deadline';
    }
    return Response::json(['exit' => $exit]);
});

// An exclusive lock on ?file=, which someone else may hold, waited for
// ?within= seconds at most and held for ?hold= seconds.
$http->get('/lock', function (Request $req, Context $ctx): Response {
    $file = fopen((string) $req->query('file'), 'c');
    $start = microtime(true);
    try {
        $locked = $ctx->withTimeout((float) ($req->query('within') ?? '5'))->run(static fn (): bool => flock($file, LOCK_EX));
    } catch (DeadlineExceeded) {
        $locked = 'deadline';
    }
    $waited = microtime(true) - $start;
    Cairo\sleep((float) ($req->query('hold') ?? '0'));
    flock($file, LOCK_UN);
    fclose($file);
    return Response::json(['locked' => $locked, 'waited' => $waited]);
});

// How many descriptors of this process are open on ?file=.
$http->get('/open', function (Request $req): Response {
    $file = (string) $req->query('file');
    $open = array_filter(glob('/proc/self/fd/*') ?: [], static fn (string $fd): bool => @readlink($fd) === $file);
    return Response::json(['open' => count($open)]);
});

// ---- a connection that outlives its request ----

// One line to the persistent connection to ?addr= and the line that
// answers it, waited for ?within= seconds at most. PHP has one such
// connection for all requests of a thread, and hands it to each that opens
// it. With ?hold=, the request first sleeps ?after= seconds and then holds
// the thread for that long: what another request waits for on the
// connection has arrived by the time this one uses it.
$http->get('/persistent', function (Request $req, Context $ctx): Response {
    Cairo\sleep((float) ($req->query('after') ?? '0'));
    for ($until = microtime(true) + (float) ($req->query('hold') ?? '0'); microtime(true) < $until;) {
    }
    [$host, $port] = explode(':', (string) $req->query('addr'));
    $conn = pfsockopen($host, (int) $port);
    try {
        fwrite($conn, $req->query('say') . "\n");
        $heard = $ctx->withTimeout((float) ($req->query('within') ?? '5'))->run(static fn (): string|false => fgets($conn));
    } catch (DeadlineExceeded) {
        $heard = 'deadline';
    } catch (RuntimeException $e) {
        $heard = $e->getMessage();
    }
    return Response::json(['said' => $req->query('say'), 'heard' => is_string($heard) ? trim($heard) : $heard]);
});

// ---- ext-sockets, at the level above ----

$connect = static function (string $addr): Socket {
    [$host, $port] = explode(':', $addr);
    $socket = socket_create(AF_INET, SOCK_STREAM, SOL_TCP);
    if ($socket === false || !socket_connect($socket, $host, (int) $port)) {
        throw new RuntimeException('connect ' . $addr . ': ' . socket_strerror(socket_last_error()));
    }
    return $socket;
};

// Sends ?secs= on a line to ?addr= and reads the line that comes back.
$http->get('/sockets/ask', function (Request $req) use ($connect): Response {
    $socket = $connect((string) $req->query('addr'));
    socket_write($socket, ($req->query('secs') ?? '1') . "\n");
    $line = socket_read($socket, 100, PHP_NORMAL_READ);
    socket_close($socket);
    return Response::text(trim((string) $line));
});

// The socket's own timeout ends a read of a peer that says nothing.
$http->get('/sockets/timeout', function (Request $req) use ($connect): Response {
    $socket = $connect((string) $req->query('addr'));
    socket_set_option($socket, SOL_SOCKET, SO_RCVTIMEO, ['sec' => 0, 'usec' => 150000]);
    $start = microtime(true);
    $read = @socket_read($socket, 100);
    return Response::json(['read' => $read, 'errno' => socket_last_error($socket), 'took' => microtime(true) - $start]);
});

// A send returns once all of it is sent, and MSG_WAITALL fills the buffer.
$http->get('/sockets/whole', function (Request $req) use ($connect): Response {
    $socket = $connect((string) $req->query('addr'));
    $sent = socket_send($socket, str_repeat('x', 4 << 20), 4 << 20, 0);
    $received = socket_recv($socket, $data, 10, MSG_WAITALL);
    return Response::json(['sent' => $sent, 'received' => $received, 'data' => $data]);
});

// Three tasks ask on ONE connection. Taking turns, in the extension or on
// the connection, each reads its own answer; `concurrent: true` is for code
// that gives each task a connection.
$http->get('/sockets/shared', function (Request $req) use ($connect): Response {
    $socket = $connect((string) $req->query('addr'));
    $ask = static function (string $who) use ($socket): string {
        socket_write($socket, "$who\n");
        return trim((string) socket_read($socket, 100, PHP_NORMAL_READ));
    };
    $tasks = array_map(static fn (string $who) => async(static fn (): string => $ask($who)), ['a', 'b', 'c']);
    return Response::json(await(all($tasks)));
});

// A connection that outlives its request, as a client kept in a static
// does: one line to ?addr= and the line that answers it, waited for
// ?within= seconds at most. A socket that has failed is replaced.
$http->get('/sockets/kept', function (Request $req, Context $ctx) use ($connect): Response {
    static $socket = null;
    $socket ??= $connect((string) $req->query('addr'));
    $say = (string) $req->query('say');
    $ask = static fn (): string|false => @socket_write($socket, $say . "\n") === false
        ? false
        : @socket_read($socket, 100, PHP_NORMAL_READ);
    try {
        $heard = $ctx->withTimeout((float) ($req->query('within') ?? '5'))->run($ask);
    } catch (DeadlineExceeded) {
        return Response::json(['said' => $say, 'heard' => 'deadline']);
    }
    if ($heard === false || $heard === '') {
        $socket = null;
        $heard = 'closed';
    }
    return Response::json(['said' => $say, 'heard' => trim($heard)]);
});

// ---- a descriptor that one task closes while another waits on it ----

// The close ends the wait at once, and the task that waited has left its
// read before what belongs to the descriptor is freed. A pipe of a child
// that writes nothing:
$http->get('/closed/pipe', function (): Response {
    $child = proc_open(['sleep', '5'], [1 => ['pipe', 'w']], $pipes);
    $start = microtime(true);
    $reader = async(static fn (): string|false => fgets($pipes[1]));
    Cairo\sleep(0.05);
    $closed = fclose($pipes[1]);
    $read = await($reader);
    $took = microtime(true) - $start;
    proc_terminate($child);
    proc_close($child);
    return Response::json(['read' => $read, 'closed' => $closed, 'took' => round($took, 2)]);
});

// And a socket of the listed extension, with `concurrent: true` (taking
// turns, the close waits for the read as every call does). ?addr= says
// nothing.
$http->get('/closed/socket', function (Request $req) use ($connect): Response {
    $socket = $connect((string) $req->query('addr'));
    $start = microtime(true);
    $reader = async(static fn (): string|false => @socket_read($socket, 100));
    Cairo\sleep(0.05);
    socket_close($socket);
    return Response::json(['read' => await($reader), 'took' => round(microtime(true) - $start, 2)]);
});

$http->serve();
