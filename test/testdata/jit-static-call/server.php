<?php

// For test/jit_static_call_test.go: $object->method() where the method is
// static, in a trace of the JIT, with the frames at every place of a page of
// the VM stack.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;

final class Made
{
    public function __construct(public int $n)
    {
    }
}

final class Calls
{
    public static function plusTwo(int $n): int
    {
        $one = $n + 1;
        $two = $one + 1;
        return $two;
    }

    // The JIT asks once, as a trace begins, whether the stack has room for
    // all of its frames. It cannot for a trace with a "new" in it, and only
    // then may the frame of plusTwo() be the one that begins a page.
    public function sum(int $times): int
    {
        $sum = 0;
        for ($i = 0; $i < $times; $i++) {
            $sum += $this->plusTwo($i);
            new Made($i);
        }
        return $sum;
    }
}

/** Each argument more moves the frames of the call by 16 bytes. */
function moved(Calls $calls, null ...$more): int
{
    return $calls->sum(3);
}

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/sums', function (): Response {
    $text = str_repeat('x', 16000);
    $beside = [];   // what lies behind a page of the stack
    for ($i = 0; $i < 200; $i++) {
        $beside[] = $text . $i;
    }
    $calls = new Calls();
    $calls->sum(1000);
    $sum = 0;
    for ($more = 0; $more < 1000; $more++) {
        $sum += moved($calls, ...array_fill(0, $more, null));
    }
    $changed = 0;
    foreach ($beside as $i => $kept) {
        $changed += $kept === $text . $i ? 0 : 1;
    }
    $jit = function_exists('opcache_get_status') ? (opcache_get_status(false) ?: []) : [];
    return Response::json([
        'sum' => $sum,
        'changed' => $changed,
        'jit' => (bool) ($jit['jit']['on'] ?? false),
        'kept' => function_exists('opcache_is_script_cached') && opcache_is_script_cached(__FILE__),
    ]);
});

return $app;
