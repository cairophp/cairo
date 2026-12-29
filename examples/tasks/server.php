<?php

// Tasks as Go has goroutines: go() starts one and returns nothing, a task
// sends what it found on a Channel, and a WaitGroup or a Group waits for
// tasks. An error that the code expects is caught in the task and sent on
// the channel; an exception that leaves a task ends its request.
//
//     cairo run examples/tasks/server.php
//     curl 'localhost:8080/prices?ids=1,2,3'
//     curl -i localhost:8080/fail

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Config;
use Cairo\Context;
use Cairo\Context\Canceled;
use Cairo\Context\TaskFailed;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Sync\Group;
use Cairo\Sync\WaitGroup;

use function Cairo\go;
use function Cairo\sleep;

if (($mode = getenv('CAIRO_MODE')) !== false && $mode !== '') {
    Config::concurrency($mode);
}
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

/** A price that takes a moment to look up, and that an unknown id has none of. */
function price(int $id): int
{
    sleep(0.05);   // a query, a call to another service
    if ($id <= 0) {
        throw new InvalidArgumentException("no product $id");
    }
    return $id * 10;
}

// One task for each id, all at once: the request takes as long as the
// slowest lookup. A task catches the error it expects and sends it on.
$http->get('/prices', function (Request $req): Response {
    $ids = array_map('intval', explode(',', $req->query('ids') ?? '1,2,3'));
    $found = new Channel(count($ids));
    $wg = new WaitGroup();
    foreach ($ids as $id) {
        $wg->go(function (int $id) use ($found): void {
            try {
                $found->send([$id, price($id)]);
            } catch (InvalidArgumentException $e) {
                $found->send([$id, $e->getMessage()]);
            }
        }, $id);
    }
    $wg->wait();
    $found->close();
    $prices = [];
    foreach ($found as [$id, $price]) {
        $prices[$id] = $price;
    }
    ksort($prices);
    return Response::json($prices);
});

// go() alone: the task answers on a channel, and the request waits there.
$http->get('/go', function (Request $req): Response {
    $done = new Channel();
    go(function (float $seconds) use ($done): void {
        sleep($seconds);
        $done->send('slept');
    }, (float) ($req->query('s') ?? 0.1));
    return Response::text($done->recv() . "\n");
});

// A WaitGroup's wait suspends its fiber alone.
$http->get('/wait', function (Request $req): Response {
    $wg = new WaitGroup();
    $wg->go(sleep(...), (float) ($req->query('s') ?? 0.1));
    $wg->wait();
    return Response::text("waited\n");
});

// A Group's tasks succeed or fail together: the first exception cancels the
// others and leaves wait(). The group took it, so the request goes on.
$http->get('/group', function (Request $req): Response {
    $ids = array_map('intval', explode(',', $req->query('ids') ?? '1,2,3'));
    $found = new Channel(count($ids));
    $canceled = 0;
    $group = new Group();
    foreach ($ids as $id) {
        $group->go(function (int $id) use ($found, &$canceled): void {
            try {
                if ($id > 0) {
                    sleep(0.2);   // the slow ones are still here when the bad one fails
                }
                $found->send(price($id));
            } catch (Canceled $e) {
                $canceled++;
                throw $e;
            }
        }, $id);
    }
    try {
        $group->wait();
    } catch (InvalidArgumentException $e) {
        sleep(0.01);   // the request itself has not ended
        return Response::json(['failed' => $e->getMessage(), 'canceled' => $canceled], 422);
    }
    $found->close();
    return Response::json(['sum' => array_sum(iterator_to_array($found))]);
});

// At most `limit` tasks of a Group run at a time.
$http->get('/group/limit', function (Request $req): Response {
    $running = $most = 0;
    $group = (new Group())->limit((int) ($req->query('limit') ?? 2));
    for ($i = 0; $i < (int) ($req->query('n') ?? 6); $i++) {
        $group->go(function (float $seconds) use (&$running, &$most): void {
            $most = max($most, ++$running);
            sleep($seconds);
            $running--;
        }, (float) ($req->query('s') ?? 0.02));
    }
    $group->wait();
    return Response::json(['most' => $most]);
});

/** A task that nobody expects to fail. */
function broken(float $after = 0.02): void
{
    if ($after > 0) {
        sleep($after);
    }
    throw new DomainException('the stock service is gone');
}

// An exception that leaves a task ends the request: the wait it is in
// throws Context\TaskFailed, and with nothing caught the answer is a 500.
$http->get('/fail', function (): Response {
    $never = new Channel();
    go(broken(...));
    return Response::text($never->recv());
});

// The same where the task that failed is the last that the group waits for.
$http->get('/fail/last', function (): Response {
    $wg = new WaitGroup();
    $wg->go(broken(...));
    $wg->wait();
    return Response::text("not reached\n");
});

// The same for a group's tasks that were cut by the failure of another.
$http->get('/fail/beside', function (): Response {
    $group = new Group();
    $group->go(fn () => sleep(5.0));
    go(broken(...));
    $group->wait();
    return Response::text("not reached\n");
});

// The same for a task that failed before the request came to wait.
$http->get('/fail/at-wait', function (): Response {
    $wg = new WaitGroup();
    $wg->go(broken(...), 0.0);
    $wg->wait();
    return Response::text("not reached\n");
});

// The same for a task that counted itself down: go() counts its end as
// well, and a count below zero is the task's failure ("negative WaitGroup
// counter"). done() is for the tasks that add() counted.
$http->get('/fail/twice', function (): Response {
    $wg = new WaitGroup();
    $wg->go(function () use ($wg): void {
        sleep(0.02);
        $wg->done();
    });
    $wg->wait();
    sleep(5.0);
    return Response::text("not reached\n");
});

// The same for a task that is a function of PHP's own, which is in no file:
// the log has its name.
$http->get('/fail/internal', function (): Response {
    go(strrev(...));
    sleep(5.0);
    return Response::text("not reached\n");
});

// A handler can catch it and still answer. Every later wait of the request
// throws it again, but for cleanup under withoutCancel().
$http->get('/fail/caught', function (Request $req, Context $ctx): Response {
    $never = new Channel();
    go(broken(...));
    try {
        $never->recv();
    } catch (TaskFailed $e) {
        $cause = $e->getPrevious();
    }
    $later = [];
    foreach (['sleep' => fn () => sleep(0.01), 'connect' => fn () => fclose(connect())] as $name => $wait) {
        try {
            $wait();
            $later[$name] = 'waited';
        } catch (TaskFailed $again) {
            $later[$name] = $again->getPrevious() === $cause ? 'the same failure' : 'another';
        }
    }
    $ctx->withoutCancel(1.0)->run(function () use (&$later): void {
        sleep(0.01);
        fclose(connect());
        $later['cleanup'] = 'waited';
    });
    return Response::json(['cause' => get_class($cause), 'message' => $cause->getMessage()] + $later, 502);
});

/**
 * A connection to this server itself.
 *
 * @return resource
 */
function connect()
{
    $addr = getenv('CAIRO_HTTP') ?: ':8080';
    $conn = @stream_socket_client('tcp://' . (str_starts_with($addr, ':') ? '127.0.0.1' . $addr : $addr), $errno, $error, 2);
    if ($conn === false) {
        throw new RuntimeException("connect: $error");
    }
    return $conn;
}

// A mistake: the count says three tasks and only two were started, so
// nothing can ever wake this request. Cairo sees that within two seconds,
// logs where each task of it waits, and the wait throws Context\Deadlock.
$http->get('/stuck', function (): Response {
    $wg = new WaitGroup();
    $wg->add(3);
    foreach ([1, 2] as $_) {
        go($wg->done(...));
    }
    $wg->wait();
    return Response::text("never reached\n");
});

// A task whose context was canceled has not failed.
$http->get('/canceled', function (Request $req, Context $ctx): Response {
    $scope = $ctx->withCancel();
    $scope->run(fn () => go(sleep(...), 10.0));
    $scope->cancel();
    sleep(0.01);
    return Response::text("the request goes on\n");
});

// Under withoutCancel() the context that a failed task ends is that one:
// what waits under it is told, and the request goes on.
$http->get('/fail/detached', function (Request $req, Context $ctx): Response {
    $apart = 'not told';
    $ctx->withoutCancel(1.0)->run(function () use (&$apart): void {
        go(broken(...));
        try {
            sleep(0.5);
        } catch (TaskFailed) {
            $apart = 'told';
        }
    });
    sleep(0.01);
    return Response::text("under withoutCancel(): $apart, and the request goes on\n");
});

// The failure of a task that still runs when its request was answered is
// only in the log.
$http->get('/fail/late', function (): Response {
    go(function (): void {
        try {
            sleep(10.0);
        } catch (Canceled) {
            throw new DomainException('too late to tell anyone');
        }
    });
    return Response::text("answered first\n");
});

$http->serve();
