<?php

// A program whose handlers are made in files that Composer's autoload runs,
// where closures of one line look the same: each thread must have each one
// from where it is written.

require __DIR__ . '/vendor/autoload.php';

use App\Routes;
use Cairo\Http\Response;
use Cairo\Http\Server;

$s = new Server(getenv('CAIRO_HTTP'));
foreach ($GLOBALS['routes'] as $path => $handler) {
    $s->get($path, $handler);
}
$s->get('/function', inAFunction());
$s->get('/condition', inACondition());
$s->get('/inner', innerOne());
$s->get('/method', Routes::ofAMethod());
$s->get('/trait', (new Routes())->ofATrait());
$s->get('/here', fn () => Response::text('here'));
$s->serve();
