<?php

// Cairo\Net: connections, listeners, datagrams and DNS from Go's net package.

declare(strict_types=1);

use Cairo\Context;
use Cairo\Context\DeadlineExceeded;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Net;
use Cairo\Net\NetException;
use Cairo\Net\Resolver;
use Cairo\Net\TimeoutException;

if (!function_exists('cairo_example_net_line')) {
    /** Dial $addr and read one line; on an offload thread the thread waits for Go. */
    function cairo_example_net_line(string $addr): ?string
    {
        $conn = Net\dial('tcp', $addr, ['timeout' => 5]);
        $line = $conn->readLine();
        $conn->close();
        return $line;
    }
}

if (!function_exists('cairo_example_net_bytes')) {
    /** Sends $data to the echo server at $addr and says whether the same bytes came back. */
    function cairo_example_net_bytes(string $addr, string $data): bool
    {
        $conn = Net\dial('tcp', $addr, ['timeout' => 5]);
        $conn->write($data);
        $back = $conn->readExactly(strlen($data));
        $conn->close();
        return $back === $data;
    }
}

return function ($http): void {
    // A line echo server and its client, both in this request.
    $http->get('/net/echo', function (Request $req): Response {
        $listener = Net\listen('tcp', '127.0.0.1:0');
        $server = Cairo\async(function () use ($listener): int {
            $conn = $listener->accept(5);
            $lines = 0;
            while (($line = $conn->readLine()) !== null) {
                $conn->write('echo: ' . $line);
                $lines++;
            }
            $conn->close();
            return $lines;
        });

        $conn = Net\dial('tcp', $listener->address);
        $conn->write("one\ntwo\n");
        $out = ['first' => $conn->readLine(), 'second' => $conn->readExactly(10)];
        $conn->write("three\n");
        $out['third'] = $conn->read();
        $conn->closeWrite();
        $out['after_close'] = $conn->readLine();
        $out['lines'] = Cairo\await($server);
        $out['remote_is_listener'] = $conn->remoteAddress === $listener->address;

        $silent = Net\dial('tcp', $listener->address);   // accepted by the backlog, never answered
        try {
            $silent->setTimeout(0.2)->read();
            $out['timeout'] = 'no exception';
        } catch (TimeoutException $e) {
            $out['timeout'] = $e->kind;
        }
        $idle = Net\listen('tcp', '127.0.0.1:0');
        try {
            $idle->accept(0.2);
            $out['accept_timeout'] = 'no exception';
        } catch (TimeoutException $e) {
            $out['accept_timeout'] = $e->kind;
        }
        $listener->close();
        try {
            Net\dial('tcp', '127.0.0.1:1');
            $out['refused'] = 'no exception';
        } catch (NetException $e) {
            $out['refused'] = $e->kind;
        }
        return Response::json($out);
    });

    // TLS client against ?addr= (a server whose CA is ?cafile=), datagrams,
    // DNS through ?dns=, and the API outside a fiber.
    $http->get('/net/more', function (Request $req): Response {
        $out = [];
        $tls = Net\dial('tls', (string) $req->query('addr'), ['cafile' => (string) $req->query('cafile')]);
        $tls->write("ping\n");
        $out['tls'] = $tls->readLine();
        try {
            Net\dial('tls', (string) $req->query('addr'));
            $out['tls_unverified'] = 'no exception';
        } catch (NetException $e) {
            $out['tls_unverified'] = $e->kind;
        }
        // A pinned certificate that is another's, and an option that dial() does not have.
        $pin = ['cafile' => (string) $req->query('cafile'), 'peer_fingerprint' => str_repeat('0', 40)];
        foreach (['tls_pinned' => $pin, 'tls_unknown' => ['verify_peers' => false]] as $case => $options) {
            try {
                Net\dial('tls', (string) $req->query('addr'), $options);
                $out[$case] = 'no exception';
            } catch (NetException $e) {
                $out[$case] = $e->getMessage();
            }
        }

        $a = Net\listenPacket('udp', '127.0.0.1:0');
        $b = Net\listenPacket('udp', '127.0.0.1:0');
        $a->writeTo('datagram', $b->address);
        [$data, $from] = $b->readFrom(1024, 2);
        $out['udp'] = ['data' => $data, 'from_a' => $from === $a->address];

        $dns = new Resolver((string) $req->query('dns'), 2);
        $out['dns'] = [
            'host' => $dns->lookupIPv4('cairo.test'),
            'txt' => $dns->lookupTXT('cairo.test'),
            'mx' => $dns->lookupMX('cairo.test'),
        ];
        try {
            $dns->lookupHost('missing.test');
            $out['dns']['missing'] = 'no exception';
        } catch (NetException $e) {
            $out['dns']['missing'] = $e->kind;
        }
        $out['localhost'] = in_array('127.0.0.1', (new Resolver())->lookupHost('localhost'), true);
        $out['offload'] = Cairo\offload('cairo_example_net_line', (string) $req->query('plain'));
        return Response::json($out);
    });

    // What a read takes at most, and a datagram from a socket with no name.
    $http->get('/net/limits', function (Request $req): Response {
        $listener = Net\listen('tcp', '127.0.0.1:0');
        $server = Cairo\async(function () use ($listener): void {
            $conn = $listener->accept(5);
            $conn->write(str_repeat('x', 200000));
            $conn->close();
        });
        $conn = Net\dial('tcp', $listener->address);
        $out = ['long' => strlen($conn->readExactly(200000))];
        foreach (['exactly' => fn () => $conn->readExactly(1 << 40), 'some' => fn () => $conn->read(1 << 40)] as $case => $read) {
            try {
                $read();
                $out[$case] = 'no exception';
            } catch (NetException $e) {
                $out[$case] = $e->getMessage();
            }
        }
        Cairo\await($server);

        $path = sys_get_temp_dir() . '/cairo-net-' . bin2hex(random_bytes(6)) . '.sock';
        $named = Net\listenPacket('unixgram', $path);
        $nameless = stream_socket_client('udg://' . $path);
        fwrite($nameless, 'hello');
        [$data, $from] = $named->readFrom(1024, 2);
        $out['nameless'] = ['data' => $data, 'from' => $from];
        $named->close();
        @unlink($path);
        return Response::json($out);
    });

    // A read that a deadline ends closes its connection: the answer to
    // "first" still comes from ?addr=, and "second" must not hear it.
    $http->get('/net/cut', function (Request $req, Context $ctx): Response {
        $conn = Net\dial('tcp', (string) $req->query('addr'));
        $conn->write("first\n");
        try {
            $out = ['first' => $ctx->withTimeout(0.1)->run(static fn (): ?string => $conn->readLine())];
        } catch (DeadlineExceeded) {
            $out = ['first' => 'deadline'];
        }
        Cairo\sleep(0.4);
        try {
            $conn->write("second\n");
            $out['second'] = $conn->readLine();
        } catch (NetException $e) {
            $out['second'] = $e->kind;
        }
        return Response::json($out);
    });

    // Bytes cross as they are: every value of a byte, text that is no
    // UTF-8, and a line longer than what a connection reads ahead.
    $http->get('/net/bytes', function (Request $req): Response {
        $data = str_repeat(implode('', array_map('chr', range(0, 255))), 2) . "\xC3\x28\xFF\xFE\x00";
        $listener = Net\listen('tcp', '127.0.0.1:0');
        $server = Cairo\async(function () use ($listener): void {
            for ($i = 0; $i < 2; $i++) {
                $conn = $listener->accept(5);
                while (($piece = $conn->read()) !== '') {
                    $conn->write($piece);
                }
                $conn->close();
            }
        });
        $conn = Net\dial('tcp', $listener->address);
        $conn->write($data);
        $out = ['length' => strlen($data), 'exact' => $conn->readExactly(strlen($data)) === $data];
        $conn->write($data);
        $some = '';
        while (strlen($some) < strlen($data)) {
            $some .= (string) $conn->read();
        }
        $out['some'] = $some === $data;
        $eol = "\x00\xFF\r";
        $conn->write("\x80\x00line" . $eol . 'rest');
        $out['line'] = $conn->readLine($eol) === "\x80\x00line" . $eol;
        $long = str_repeat("\xF0", 20000) . "\n";
        $conn->write($long);
        $out['rest'] = $conn->readExactly(4) === 'rest';
        $out['long_line'] = $conn->readLine() === $long;
        $conn->close();
        $out['offload'] = Cairo\offload('cairo_example_net_bytes', $listener->address, $data);
        Cairo\await($server);
        $listener->close();

        $a = Net\listenPacket('udp', '127.0.0.1:0');
        $b = Net\listenPacket('udp', '127.0.0.1:0');
        $out['datagram_written'] = $a->writeTo($data, $b->address);
        [$got] = $b->readFrom(2048, 2);
        $out['datagram'] = $got === $data;
        return Response::json($out);
    });

    // Reads a line that the server at ?addr= sends after a pause.
    $http->get('/net/line', function (Request $req): Response {
        return Response::json(['line' => cairo_example_net_line((string) $req->query('addr'))]);
    });
};
