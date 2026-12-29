<?php

// offload() in a program: before its servers start, where there is no offload
// thread, and beside them. A job ends in the same way in both.

use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\OffloadException;

use function Cairo\go;
use function Cairo\offload;

function job(string $word): object
{
    if ($word === 'bad') {
        throw new DomainException('not this word');
    }
    return (object) ['word' => strtoupper($word)];
}

function jobs(string $when): string
{
    $said = [offload('job', $when)->word];
    try {
        offload('job', 'bad');
    } catch (OffloadException $e) {
        $said[] = $e->getMessage();
    }
    return implode(', ', $said);
}

echo jobs('before'), "\n";
if (($addr = getenv('CAIRO_SERVES')) !== false) {
    $s = new Server($addr);
    $s->get('/', fn () => Response::text(jobs('request')));
    // Some of these jobs come while the servers start.
    go(function () use ($s): void {
        for ($i = 0; $i < 2000; $i++) {
            if (offload('job', "n$i")->word !== "N$i") {
                echo "wrong: $i\n";
            }
        }
        echo jobs('beside'), "\n";
        $s->shutdown();
    });
    $s->serve();
}
echo jobs('after'), "\n";
