<?php

// For test/tasks_test.go: go(), Sync\WaitGroup and Sync\Group in a script
// of `cairo php`, and what the script sees of a task that failed.

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Context;
use Cairo\Context\TaskFailed;
use Cairo\Sync\Group;
use Cairo\Sync\WaitGroup;

use function Cairo\go;
use function Cairo\sleep;

/** Seconds since $since, a reading of hrtime(true). */
function took(int $since): float
{
    return (hrtime(true) - $since) / 1e9;
}

$began = hrtime(true);
$wg = new WaitGroup();
$out = new Channel(50);
for ($i = 0; $i < 50; $i++) {
    $wg->go(function (int $i) use ($out): void {
        sleep(0.2);
        $out->send($i);
    }, $i);
}
$wg->wait();
$sum = 0;
while ($out->tryRecv($value)) {
    $sum += $value;
}
echo "50 tasks that sleep: sum $sum, ", took($began) < 1.0 ? 'together' : 'one after another', "\n";

$order = [];
go(function () use (&$order): void {
    $order[] = 'the task runs until its first wait';
    sleep(0.0);
    $order[] = 'the task goes on';
});
$order[] = 'go() returned';
sleep(0.01);
echo implode(', ', $order), "\n";

$wg = new WaitGroup();
$wg->add(2);
go(function () use ($wg): void {
    sleep(0.01);
    $wg->done();
    $wg->done();
});
$wg->wait();
$wg->wait();
echo "add() and done(): waited, and a wait with nothing to wait for returns\n";
try {
    $wg->done();
} catch (LogicException $e) {
    echo 'one done() too many: ', $e->getMessage(), "\n";
}

$waiters = new WaitGroup();
$wg = new WaitGroup();
$wg->add();
$woken = 0;
for ($i = 0; $i < 3; $i++) {
    $waiters->go(function () use ($wg, &$woken): void {
        $wg->wait();
        $woken++;
    });
}
$wg->done();
$waiters->wait();
echo "three fibers in wait(): $woken woken\n";

$began = hrtime(true);
$group = new Group();
$group->go(function (): void {
    sleep(5.0);
    echo "never\n";
});
$group->go(function (): void {
    sleep(0.05);
    throw new RuntimeException('boom');
});
$group->go(function (): void {
    sleep(0.1);
    throw new RuntimeException('the second failure');
});
try {
    $group->wait();
    echo "no error\n";
} catch (RuntimeException $e) {
    echo 'group: ', $e->getMessage(), took($began) < 1.0 ? ', and the others were canceled' : ', late', "\n";
}
echo 'the group\'s context: ', get_class($group->context()->err()), "\n";

$group = (new Group())->limit(2);
$most = $running = 0;
for ($i = 0; $i < 6; $i++) {
    $group->go(function () use (&$most, &$running): void {
        $most = max($most, ++$running);
        sleep(0.02);
        $running--;
    });
}
$group->wait();
echo "a limit of 2: at most $most at a time\n";
foreach ([static fn () => (new Group())->limit(0), static function (): void {
    $group = new Group();
    $group->go(sleep(...), 0.01);
    $group->limit(2);
}] as $misuse) {
    try {
        $misuse();
    } catch (ValueError | LogicException $e) {
        echo get_class($e), ': ', $e->getMessage(), "\n";
    }
}

// A task under a context of its own: its end is not a failure.
$scope = Context::current()->withCancel();
$scope->run(static fn () => go(sleep(...), 5.0));
$scope->cancel();
sleep(0.01);
echo "a canceled task: the script goes on\n";

// Under withoutCancel() the context that a failed task ends is that one.
$apart = Context::current()->withoutCancel(5.0);
$apart->run(function (): void {
    go(function (): void {
        sleep(0.01);
        throw new DomainException('apart');
    });
    try {
        sleep(1.0);
        echo "slept\n";
    } catch (TaskFailed $e) {
        echo 'under withoutCancel(): its own waits throw (', $e->getPrevious()->getMessage(), ")\n";
    }
});
sleep(0.01);
echo "and the script goes on\n";

// An exception that leaves a task ends the script's context, and the
// script's other tasks are told as the script is.
$never = new Channel();
$told = new WaitGroup();
$beside = 'not told';
$told->go(function () use (&$beside): void {
    try {
        sleep(5.0);
    } catch (TaskFailed $e) {
        $beside = 'told';
        throw $e;   // the failure it was told of is not a second one
    }
});
go(function (): void {
    sleep(0.05);
    throw new DomainException('lost');
});
$began = hrtime(true);
try {
    $never->recv();
} catch (TaskFailed $e) {
    echo 'in a wait: ', get_class($e), ' (', $e->getMessage(), '), caused by ', get_class($e->getPrevious()), "\n";
}
Context::current()->withoutCancel(1.0)->run($told->wait(...));
echo "a task beside it: $beside", took($began) < 1.0 ? ' at once' : ' late', "\n";
try {
    sleep(0.01);
    echo "slept\n";
} catch (TaskFailed) {
    echo "the next wait throws it again\n";
}
try {
    $told->wait();
    echo "waited\n";
} catch (TaskFailed) {
    echo "and so does the wait() of a group whose task failed, with nothing to wait for\n";
}
Context::current()->withoutCancel(1.0)->run(function (): void {
    sleep(0.01);
    echo "cleanup under withoutCancel() can wait\n";
});
