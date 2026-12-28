<?php

// What requests were answered with, as the access log and the metrics tell
// it, and a streamBody() route whose client is slow to read
// (test/answered_test.go).

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Stream;
use Cairo\Middleware;

use function Cairo\sleep;

$app = new App();
$http = $app->http((string) getenv('CAIRO_HTTP'))->metrics('/metrics')->use(Middleware::accessLog());

$http->get('/hints', function (Request $req): Response {
    $req->earlyHints(['Link' => '</style.css>; rel=preload; as=style']);
    return Response::text('teapot', 418);
});

$http->get('/fails', fn (): Response => Response::stream(function (Stream $out): void {
    $out->write("so far so good\n");
    throw new RuntimeException('failed halfway');
}, 202));

// More than a connection holds, so it is on its way while its client waits.
$http->get('/large', fn (): Response => Response::text(str_repeat('x', 16 << 20)))->streamBody();

$http->get('/wait', function (Request $req, Context $ctx): Response {
    sleep(0.05);
    return Response::text('waited');
});

return $app;
