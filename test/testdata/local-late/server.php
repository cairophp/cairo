<?php

// A registration of a request-local static that comes late: from the
// destructor of a value that a request left in a registered static, which
// runs when the request's values are let go of.

declare(strict_types=1);

use Cairo\Http\Response;
use Cairo\RequestLocal;

final class State
{
    public static ?object $thing = null;
    /** @var list<string> the thread's own on purpose: what happened */
    public static array $log = [];
}

final class Late
{
    public static string $value = 'boot';
}

final class Registers
{
    public function __destruct()
    {
        try {
            RequestLocal::register(Late::class, 'value');
            State::$log[] = 'registered';
        } catch (Throwable $e) {
            State::$log[] = $e->getMessage();
        }
    }
}

$app = (new Cairo\App())->threads(1);
RequestLocal::register(State::class, 'thing');
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/leave', function (): Response {
    State::$thing = new Registers();
    return Response::text('ok');
});
$http->get('/log', fn (): Response => Response::json(State::$log));

return $app;
