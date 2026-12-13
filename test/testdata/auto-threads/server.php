<?php

// An app that names no number of threads: 'auto'.

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

$app = new App();
$app->http('127.0.0.1:8080')->get('/', fn (Request $req, Context $ctx): Response => Response::text('hello'));

return $app;
