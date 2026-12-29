<?php

// New code for a running program.
//
//     cairo run --watch examples/reload/server.php
//
// With --watch, Cairo looks at the files of the program and starts it anew
// when one changes: change greeting.php while this runs, and the next
// request has it. Without it, `kill -USR1 <pid>` does the same once. The
// program starts from its first line, in the same process, once the requests
// that it holds (/slow) have had their answers with the code they began with.

declare(strict_types=1);

use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Http\Stream;

use function Cairo\offload;
use function Cairo\sleep;

require __DIR__ . '/greeting.php';

$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/{$}', fn (): Response => Response::text(greeting()));

// Begins its answer at once and ends it after ?seconds=, with the code the
// request began with.
$http->get('/slow', fn (Request $req): Response => Response::stream(function (Stream $out) use ($req): void {
    $out->write('began ');
    sleep((float) ($req->query('seconds') ?? '1'));
    $out->write(greeting());
}, headers: ['Content-Type' => 'text/plain; charset=utf-8']));

// The offload threads have the new code too.
$http->get('/offload', fn (): Response => Response::text(offload('greeting')));

// Which directory the program runs in: a deploy that points a link at a new
// release and sends the signal is served from there.
$http->get('/where', fn (): Response => Response::text(basename(__DIR__)));

$http->serve();
