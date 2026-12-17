<?php

// Sets what conflict.yml sets: the server must not start.

declare(strict_types=1);

$app = new Cairo\App();
$app->threads(4);
$app->http()->get('/', fn () => Cairo\Http\Response::text('no'));
return $app;
