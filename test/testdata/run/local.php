<?php

// What the program sets of a request's own values (a registered static, the
// environment) is what each request starts from, and no request changes it.

use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\RequestLocal;

final class Tenant
{
    public static string $current = 'none';
}

RequestLocal::register(Tenant::class, 'current');
Tenant::$current = 'default';
putenv('REGION=main');

$s = new Server(getenv('CAIRO_HTTP'));
$s->get('/', function (): Response {
    $was = Tenant::$current . ' ' . getenv('REGION');
    Tenant::$current = 'changed';
    putenv('REGION=changed');
    usleep(2000);
    return Response::text("$was, " . Tenant::$current . ' ' . getenv('REGION'));
});
$s->serve();
echo Tenant::$current, ' ', getenv('REGION'), "\n";
