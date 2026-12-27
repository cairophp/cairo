<?php

// A server file that fails once it has its App: the start ends there.

declare(strict_types=1);

$app = new Cairo\App();
$app->http(getenv('CAIRO_HTTP') ?: ':8080');

throw new RuntimeException('this app does not start');
