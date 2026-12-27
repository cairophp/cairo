<?php

// For test/sleep_in_c_test.go: who parks a sleep. cairo_sleep() (under.c)
// parks a fiber of a request or of a script's task from C and says true;
// where it says false, nothing was done and Cairo\sleep() decides in PHP.

declare(strict_types=1);

use Cairo\Context;

use function Cairo\async;
use function Cairo\await;
use function Cairo\sleep;

/** How long $fn took, in milliseconds, and what it threw. */
function timed(callable $fn): string
{
    $began = hrtime(true);
    try {
        $said = var_export($fn(), true);
    } catch (\Throwable $e) {
        $said = $e::class;
    }
    $ms = intdiv(hrtime(true) - $began, 1_000_000);
    return $said . ($ms < 15 ? ' at once' : ($ms < 200 ? ' after its time' : ' late'));
}

$show = static function (string $what, callable $fn): void {
    echo $what, ': ', timed($fn), "\n";
};

$show('in the script', static fn () => \cairo_sleep(0.02));
$show('in a task', static fn () => await(async(static fn () => \cairo_sleep(0.02))));
$show('no time', static fn () => \cairo_sleep(0.0));
$show('a negative time', static fn () => \cairo_sleep(-1.0));
$show('no number', static fn () => \cairo_sleep(NAN));
$show('past its deadline', static fn () => Context::current()->withTimeout(0.02)->run(static fn () => \cairo_sleep(5.0)));
$show('thirty years under a deadline', static fn () => Context::current()->withTimeout(0.02)->run(static fn () => \cairo_sleep(1e9)));
$show('for ever under a deadline', static fn () => Context::current()->withTimeout(0.02)->run(static fn () => \cairo_sleep(INF)));
$show('under an ended context', static function () {
    $ctx = Context::current()->withCancel();
    $ctx->cancel();
    return $ctx->run(static fn () => \cairo_sleep(5.0));
});
$show('canceled meanwhile', static function () {
    $ctx = Context::current()->withCancel();
    async(static function () use ($ctx): void {
        sleep(0.02);
        $ctx->cancel();
    });
    return $ctx->run(static fn () => \cairo_sleep(5.0));
});
// A fiber that the script made itself is bound to no context: the wait is
// PHP's to decide, which refuses it there as it always has.
$show('in a fiber of the script', static function () {
    $said = [];
    $fiber = new Fiber(static function () use (&$said): void {
        $said[] = \cairo_sleep(0.02);
        try {
            sleep(0.02);
        } catch (\LogicException) {
            $said[] = 'refused';
        }
    });
    $fiber->start();
    return $said === [false, 'refused'];
});
