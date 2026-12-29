<?php

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;

$app = new App();
$app->http()->get('/', static fn () => Response::json([
    'hooks' => $app->hookFlags(),
    'listed' => $app->nonBlockingList(),
    'blocked' => $app->blockingList(),
]));

return $app;
