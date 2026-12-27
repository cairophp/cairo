<?php

// For test/handoff_test.go: fibers that wake each other, so that the one
// that begins to wait finds the next one ready and hands its thread to it
// (handoff() in internal/core/fibers.c). probe.handoffs is the tests'
// binary's count of those switches (test/probe/handoff.go).

declare(strict_types=1);

use Cairo\App;
use Cairo\Channel;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Native;
use Cairo\RequestLocal;
use Cairo\World;

use function Cairo\all;
use function Cairo\async;
use function Cairo\await;
use function Cairo\sleep;

/** What a request keeps for itself in a static. */
final class Mine
{
    public static string $who = 'nobody';
}

/** What a world keeps for itself in a static. */
final class Shop
{
    public static string $name = 'none';
}

/** What a fiber of a request did after the fatal error of /fatal. */
final class Late
{
    public static string $ran = 'no fiber ran';
}

RequestLocal::register(Mine::class, 'who');

function handoffs(): int
{
    return (int) Native::call('probe.handoffs');
}

$app = new App();
$http = $app->http((string) getenv('CAIRO_HTTP'));

$http->get('/ok', static fn (): Response => Response::text("ok\n"));

// Two fibers pass a number back and forth ?n times.
$http->get('/trips', static function (Request $req): Response {
    $n = (int) $req->query('n');
    $ping = new Channel();
    $pong = new Channel();
    $before = handoffs();
    $echo = async(static function () use ($ping, $pong): void {
        foreach ($ping as $v) {
            $pong->send($v + 1);
        }
    });
    $sum = 0;
    for ($i = 0; $i < $n; $i++) {
        $ping->send($i);
        $sum += $pong->recv();
    }
    $ping->close();
    await($echo);
    return Response::json(['sum' => $sum, 'handoffs' => handoffs() - $before]);
});

// Ten tasks wait at a gate each, are let through in order, and each lets
// the others go first once: the order they ran in.
$http->get('/order', static function (): Response {
    $log = [];
    $gates = $tasks = [];
    for ($i = 0; $i < 10; $i++) {
        $gates[$i] = new Channel();
        $tasks[] = async(static function () use ($i, $gates, &$log): void {
            $gates[$i]->recv();
            $log[] = $i;
            sleep(0);
            $log[] = 100 + $i;
        });
    }
    $before = handoffs();
    foreach ($gates as $gate) {
        $gate->send(true);
    }
    await(all($tasks));
    return Response::json(['log' => $log, 'handoffs' => handoffs() - $before]);
});

// A request keeps ?who in a registered static, in its environment, as its
// last error and in a static of a world of its own, and lets the thread's
// other fibers go first again and again for ?ms: how often it then found
// another's.
$http->get('/mine', static function (Request $req): Response {
    $who = (string) $req->query('who');
    $end = hrtime(true) + (int) $req->query('ms') * 1_000_000;
    $before = handoffs();
    Mine::$who = $who;
    putenv("WHO=$who");
    $apart = $req->query('world') !== null;   // Shop's static is the thread's unless a world has it
    $run = static function () use ($who, $end, $apart): array {
        Shop::$name = $who;
        $wrong = $turns = 0;
        for (; hrtime(true) < $end; $turns++) {
            @trigger_error($who, E_USER_NOTICE);
            sleep(0);
            if (Mine::$who !== $who || getenv('WHO') !== $who || ($apart && Shop::$name !== $who)
                || (error_get_last()['message'] ?? '') !== $who) {
                $wrong++;
            }
        }
        return [$wrong, $turns];
    };
    [$wrong, $turns] = $apart ? (new World())->run($run) : $run();
    return Response::json(['wrong' => $wrong, 'turns' => $turns, 'handoffs' => handoffs() - $before]);
});

// A fiber that the app made itself waits for a task, behind a task of the
// request that waits for the same one and then sleeps: that one begins its
// sleep with the app's fiber as the next that is ready. Whose value of the
// request's static the app's fiber found.
$http->get('/stranger', static function (): Response {
    Mine::$who = 'the request';
    $seen = 'nothing';
    $before = handoffs();
    $task = async(static fn () => sleep(0.02));
    async(static function () use ($task): void {
        await($task);
        sleep(0.01);
    });
    $stranger = new Fiber(static function () use ($task, &$seen): void {
        await($task);
        $seen = Mine::$who;
    });
    $stranger->start();
    sleep(0.1);
    return Response::json(['seen' => $seen, 'mine' => Mine::$who, 'handoffs' => handoffs() - $before]);
});

// Two fibers pass a number back and forth for ?ms, with no other wait.
$http->get('/busy', static function (Request $req): Response {
    $end = hrtime(true) + (int) $req->query('ms') * 1_000_000;
    $ping = new Channel();
    $pong = new Channel();
    async(static function () use ($ping, $pong): void {
        foreach ($ping as $v) {
            $pong->send($v);
        }
    });
    for ($trips = 0; hrtime(true) < $end; $trips++) {
        $ping->send($trips);
        $pong->recv();
    }
    $ping->close();
    return Response::json(['trips' => $trips]);
});

// A request that sleeps ?ms: how long it took, in milliseconds.
$http->get('/nap', static function (Request $req): Response {
    $began = hrtime(true);
    sleep((int) $req->query('ms') / 1000);
    return Response::text((string) intdiv(hrtime(true) - $began, 1_000_000));
});

// A fatal error in a fiber that another one handed the thread to, with a
// third one ready. The shutdown function then suspends a fiber of its own
// the way a wait does: no fiber of the request runs for it, and it notes
// what did.
$http->get('/fatal', static function (): Response {
    register_shutdown_function(static function (): void {
        $fiber = new Fiber(static fn () => \cairo_suspend());
        $fiber->start();
        file_put_contents((string) getenv('NOTE_FILE'), Late::$ran . "\ndone\n");
    });
    $ping = new Channel();
    $pong = new Channel();
    $gate = new Channel();
    async(static function () use ($gate): void {
        $gate->recv();
        Late::$ran = 'a fiber of the request ran';
    });
    async(static function () use ($ping, $pong, $gate): void {
        foreach ($ping as $v) {
            if ($v === 50) {
                $gate->send(true);   // the third fiber is ready
                require __DIR__ . '/../fatal-shutdown/twice.php';
                require __DIR__ . '/../fatal-shutdown/twice.php';
            }
            $pong->send($v);
        }
    });
    for ($i = 0; ; $i++) {
        $ping->send($i);
        $pong->recv();
    }
});

return $app;
