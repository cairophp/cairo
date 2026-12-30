<?php

declare(strict_types=1);

// A folder of scripts beside the program's own routes: classic mode's alone.

$http = new Cairo\Http\Server(getenv('CAIRO_HTTP') ?: ':8080');
$http->scripts(__DIR__ . '/site');
$http->serve();
