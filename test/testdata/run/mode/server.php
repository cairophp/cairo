<?php

declare(strict_types=1);

use Cairo\Config;
use Cairo\Http\{Response, Server};

use function Cairo\{go, sleep};

require __DIR__ . '/names.php';

// A program that says which mode its servers have and what PHP_SAPI is, in
// its own code and in its handlers.
if (($mode = getenv('MODE_IN_CODE')) !== false) {
    Config::concurrency($mode);
}
$say = static function (string $where): void {
    echo "$where: ", name(), "\n";
};
register_shutdown_function($say, 'shutdown');
$say('top');

$server = new Server(getenv('CAIRO_HTTP'));
$server->get('/', static function (): Response {
    $before = name();
    sleep(0.05);   // others run meanwhile: the program's task and other requests
    return Response::text(implode(', ', [Config::mode(), $before, name(), PHP_SAPI]));
});
go(static function () use ($say): void {
    $names = [];
    for ($i = 0; $i < 20; $i++) {
        $names[name()] = true;
        sleep(0.01);
    }
    $say('task ' . count($names));
});
$server->serve();
$say('after');
