<?php

// For test/world_fault_test.go: a world that leaves with 40 values of its
// own grows its arrays twice (to 32, then to 64), and the second growth
// fails (probe.fail_world_room, in the tests' binary only). The thread's PHP
// ends with that fatal error, and its shutdown function says what the
// statics held then: the world's values, as the move was undone.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;
use Cairo\Native;
use Cairo\World;

final class S
{
    public static string $a0 = 'd';
    public static string $a1 = 'd';
    public static string $a2 = 'd';
    public static string $a3 = 'd';
    public static string $a4 = 'd';
    public static string $a5 = 'd';
    public static string $a6 = 'd';
    public static string $a7 = 'd';
    public static string $a8 = 'd';
    public static string $a9 = 'd';
    public static string $a10 = 'd';
    public static string $a11 = 'd';
    public static string $a12 = 'd';
    public static string $a13 = 'd';
    public static string $a14 = 'd';
    public static string $a15 = 'd';
    public static string $a16 = 'd';
    public static string $a17 = 'd';
    public static string $a18 = 'd';
    public static string $a19 = 'd';
    public static string $a20 = 'd';
    public static string $a21 = 'd';
    public static string $a22 = 'd';
    public static string $a23 = 'd';
    public static string $a24 = 'd';
    public static string $a25 = 'd';
    public static string $a26 = 'd';
    public static string $a27 = 'd';
    public static string $a28 = 'd';
    public static string $a29 = 'd';
    public static string $a30 = 'd';
    public static string $a31 = 'd';
    public static string $a32 = 'd';
    public static string $a33 = 'd';
    public static string $a34 = 'd';
    public static string $a35 = 'd';
    public static string $a36 = 'd';
    public static string $a37 = 'd';
    public static string $a38 = 'd';
    public static string $a39 = 'd';
}

register_shutdown_function(static function (): void {
    error_log('statics at the end: ' . implode(',', [S::$a0, S::$a1, S::$a2, S::$a3, S::$a4, S::$a5, S::$a6, S::$a7, S::$a8, S::$a9, S::$a10, S::$a11, S::$a12, S::$a13, S::$a14, S::$a15, S::$a16, S::$a17, S::$a18, S::$a19, S::$a20, S::$a21, S::$a22, S::$a23, S::$a24, S::$a25, S::$a26, S::$a27, S::$a28, S::$a29, S::$a30, S::$a31, S::$a32, S::$a33, S::$a34, S::$a35, S::$a36, S::$a37, S::$a38, S::$a39]));
});

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->get('/fault', function (): Response {
    (new World())->run(static function (): void {
        S::$a0 = 'w';
        S::$a1 = 'w';
        S::$a2 = 'w';
        S::$a3 = 'w';
        S::$a4 = 'w';
        S::$a5 = 'w';
        S::$a6 = 'w';
        S::$a7 = 'w';
        S::$a8 = 'w';
        S::$a9 = 'w';
        S::$a10 = 'w';
        S::$a11 = 'w';
        S::$a12 = 'w';
        S::$a13 = 'w';
        S::$a14 = 'w';
        S::$a15 = 'w';
        S::$a16 = 'w';
        S::$a17 = 'w';
        S::$a18 = 'w';
        S::$a19 = 'w';
        S::$a20 = 'w';
        S::$a21 = 'w';
        S::$a22 = 'w';
        S::$a23 = 'w';
        S::$a24 = 'w';
        S::$a25 = 'w';
        S::$a26 = 'w';
        S::$a27 = 'w';
        S::$a28 = 'w';
        S::$a29 = 'w';
        S::$a30 = 'w';
        S::$a31 = 'w';
        S::$a32 = 'w';
        S::$a33 = 'w';
        S::$a34 = 'w';
        S::$a35 = 'w';
        S::$a36 = 'w';
        S::$a37 = 'w';
        S::$a38 = 'w';
        S::$a39 = 'w';
        Native::call('probe.fail_world_room', ['n' => 2]);
        Cairo\sleep(0.01);
    });
    return Response::text("after\n");
});
$http->get('/ok', fn (): Response => Response::text("ok\n"));
return $app;
