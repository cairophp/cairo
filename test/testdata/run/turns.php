<?php

// Two tasks of a program: one computes, the other wakes every few
// milliseconds, which it can only while the first one gives way.

declare(strict_types=1);

use Cairo\Http\Response;
use Cairo\Http\Server;

use function Cairo\go;

if ($argv[1] === 'server') {
    $s = new Server((string) getenv('CAIRO_HTTP'));
    $s->get('/', fn (): Response => Response::text('up'));
    go(fn () => $s->serve());
}
$turns = 0;
go(function () use (&$turns): void {
    while (true) {
        Cairo\sleep(0.005);
        $turns++;
    }
});
$end = microtime(true) + 0.6;
while (microtime(true) < $end) {
}
echo $turns >= 5 ? "took turns\n" : ($turns === 0 ? "kept the thread\n" : "$turns turns\n");
