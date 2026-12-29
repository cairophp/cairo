<?php

// For test/late_waits_test.go: what the waits that begin in C keep of the
// fibers that wait (internal/core/parked.c, under.c). A wait that begins
// after its context's deadline passed, which its fiber computed past, and
// the waits of one deadline that end early beside those that their timers
// end.

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Context;
use Cairo\Sync\Mutex;
use Cairo\Sync\WaitGroup;

use function Cairo\select;
use function Cairo\sleep;

/**
 * A wait in $in that begins 20 ms past its context's deadline: what it
 * threw, and how soon.
 */
function late(string $in): string
{
    return Context::current()->withTimeout(0.02)->run(static function () use ($in): string {
        for ($until = hrtime(true) + 40_000_000; hrtime(true) < $until;) {
            // computes past the deadline, with no wait
        }
        $lock = new Mutex();
        $lock->lock();
        $began = hrtime(true);
        try {
            match ($in) {
                'recv' => (new Channel())->recv(),
                'send' => (new Channel())->send(1),
                'sleep' => sleep(5.0),
                'select' => select([new Channel()]),
                'lock' => $lock->lock(),
            };
            $said = 'nothing thrown';
        } catch (\Throwable $e) {
            $said = $e::class;
        }
        $lock->unlock();
        return $said . (hrtime(true) - $began < 15_000_000 ? ' at once' : ' late');
    });
}

/**
 * Twenty tasks sleep 1 to 20 ms under one deadline while two others pass a
 * number back and forth under it, whose waits end early: what was wrong
 * with when the sleepers woke. They wake in the order their times were up,
 * which is not always the order of their lengths: the thread can be kept
 * for a millisecond between the starts of two of them.
 *
 * @return list<string>
 */
function mixed(int $trips): array
{
    return Context::current()->withTimeout(30.0)->run(static function () use ($trips): array {
        $wrong = $due = $latest = [];
        $sleepers = new WaitGroup();
        for ($ms = 20; $ms >= 1; $ms--) {
            $sleepers->go(static function () use ($ms, &$due, &$wrong): void {
                $until = hrtime(true) + $ms * 1_000_000;
                sleep($ms / 1000);
                if (hrtime(true) < $until) {
                    $wrong[] = "the sleep of $ms ms ended early";
                }
                $due[] = [$ms, $until];
            });
            // The task has begun its sleep: its time is up by then at the latest.
            $latest[$ms] = hrtime(true) + $ms * 1_000_000;
        }
        $ping = new Channel();
        $pong = new Channel();
        $echo = new WaitGroup();
        $echo->go(static function () use ($ping, $pong): void {
            foreach ($ping as $v) {
                $pong->send($v + 1);
            }
        });
        $sum = 0;
        for ($i = 0; $i < $trips; $i++) {
            $ping->send($i);
            $sum += $pong->recv();
        }
        $ping->close();
        $echo->wait();
        $sleepers->wait();
        if ($sum !== intdiv($trips * ($trips + 1), 2)) {
            $wrong[] = "the trips summed to $sum";
        }
        if (count($due) !== 20) {
            $wrong[] = count($due) . ' sleepers woke';
        }
        // When a sleep's time is up is its own reading of the clock, which
        // came after $until was read and before $latest was: the thread can
        // have lost its CPU for a few ms between any two of them.
        for ($i = 1; $i < count($due); $i++) {
            [$before, $last] = $due[$i - 1];
            $ms = $due[$i][0];
            if ($latest[$ms] < $last) {
                $wrong[] = sprintf(
                    'the sleep of %d ms woke before the one of %d ms, whose time was up %d µs sooner',
                    $before,
                    $ms,
                    intdiv($last - $latest[$ms], 1000),
                );
            }
        }
        return $wrong;
    });
}
