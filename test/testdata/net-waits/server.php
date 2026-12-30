<?php

// Cairo\Net where a wait ends early or has nothing to wait for, and what a
// PHP thread leaves open when a fatal error ends it.

declare(strict_types=1);

use Cairo\App;
use Cairo\Channel;
use Cairo\Grpc\Client;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Net;
use Cairo\Net\NetException;
use Cairo\Net\TimeoutException;

use function Cairo\go;

/** What $wait returned, or the kind of its exception. */
function outcome(callable $wait): mixed
{
    try {
        return $wait();
    } catch (NetException $e) {
        return $e->kind;
    }
}

/** @return array{0: Net\Conn, 1: Net\Conn} the two ends of a connection */
function pair(): array
{
    $listener = Net\listen('tcp', '127.0.0.1:0');
    return [Net\dial('tcp', $listener->address), $listener->accept(5)];
}

$app = new App();
$http = $app->http((string) getenv('CAIRO_HTTP'));

// A length of 0 in front of a message with no body, and the next message.
$http->get('/empty', function (): Response {
    [$us, $peer] = pair();
    $us->setTimeout(1);
    $peer->write("\0next");
    $length = ord($us->readExactly(1));
    return Response::json([
        'body' => outcome(fn () => $us->readExactly($length)),
        'some' => outcome(fn () => $us->read(0)),
        'line' => outcome(fn () => $us->readLine("\n", 0)),
        'negative' => outcome(fn () => $us->readExactly(-1)),
        'next' => outcome(fn () => $us->readExactly(4)),
    ]);
});

// What had arrived of a line or a message when its read gave up.
$http->get('/pieces', function (): Response {
    [$us, $peer] = pair();
    $us->setTimeout(0.05);
    $out = [];
    foreach (['line' => fn () => $us->readLine(), 'exact' => fn () => $us->readExactly(6), 'some' => fn () => $us->read()] as $case => $read) {
        $peer->write('HE');
        $out[$case][] = outcome($case === 'some' ? fn () => $us->readLine() : $read);
        $peer->write('LL');
        $out[$case][] = outcome($case === 'some' ? fn () => $us->readExactly(9) : $read);
        $peer->write("O\n");
        Cairo\sleep(0.02);
        $out[$case][] = outcome($read);
    }
    $out['left'] = outcome(fn () => $us->readLine());
    return Response::json($out);
});

// Tasks that wait on one socket, each with a time limit of its own.
$http->get('/limits', function (): Response {
    $listener = Net\listen('tcp', '127.0.0.1:0');
    $udp = Net\listenPacket('udp', '127.0.0.1:0');
    [$conn, $peer] = pair();
    $waits = [
        'accept' => fn (?float $limit) => $listener->accept($limit)->read(),
        'datagram' => fn (?float $limit) => $udp->readFrom(100, $limit)[0],
        'read' => fn (?float $limit) => $conn->setTimeout($limit)->read(),
    ];
    $out = [];
    foreach ($waits as $case => $wait) {
        $ends = new Channel(3);
        foreach ([null, 0.1, 5.0] as $limit) {
            go(fn () => $ends->send([(string) $limit, outcome(fn () => $wait($limit))]));
        }
        // The one with 0.1 s ends first, with nothing for any of them.
        $out[$case] = [$ends->recv()];
        for ($i = 0; $i < 2; $i++) {
            match ($case) {
                'accept' => Net\dial('tcp', $listener->address)->write('hello'),
                'datagram' => Net\listenPacket('udp', '127.0.0.1:0')->writeTo('hello', $udp->address),
                'read' => $peer->write('hello'),
            };
            $out[$case][] = $ends->recv()[1];
        }
    }
    return Response::json($out);
});

// Datagrams to a path and to a name.
$http->get('/datagrams', function (): Response {
    $paths = [];
    foreach (['a', 'b'] as $end) {
        $paths[] = sys_get_temp_dir() . '/cairo-net-' . $end . bin2hex(random_bytes(6)) . '.sock';
    }
    [$a, $b] = array_map(fn (string $path) => Net\listenPacket('unixgram', $path), $paths);
    $out = ['unix' => outcome(fn () => [$a->writeTo('hello', $paths[1]), $b->readFrom(100, 2) === ['hello', $paths[0]]])];
    array_map('unlink', $paths);

    $a = Net\listenPacket('udp4', '127.0.0.1:0');
    $b = Net\listenPacket('udp4', '127.0.0.1:0');
    $port = substr((string) strrchr($b->address, ':'), 1);
    $out['name'] = outcome(fn () => [$a->writeTo('hello', 'localhost:' . $port, 2), $b->readFrom(100, 2)[0]]);
    $out['no port'] = outcome(fn () => $a->writeTo('hello', 'localhost'));
    $out['no such port'] = outcome(fn () => $a->writeTo('hello', 'localhost:99999'));
    return Response::json($out);
});

// Opens one of each for the test at ?addr= and ?grpc=, and tells it the
// listener's address: then the thread ends, and nothing closes them.
$http->get('/fatal', function (Request $req): Response {
    static $kept = [];
    $listener = Net\listen('tcp', '127.0.0.1:0');
    $conn = Net\dial('tcp', (string) $req->query('addr'));
    $client = new Client((string) $req->query('grpc'), ['protos' => [__DIR__ . '/numbers.proto']]);
    $stream = $client->stream('numbers.Numbers/Take');
    $stream->send(['n' => 1]);
    $kept = [$listener, $conn, $stream];
    $conn->write($listener->address . "\n");
    $conn->readLine();
    eval('function strlen() {}');   // PHP ends the thread
    return Response::text('');
});

return $app;
