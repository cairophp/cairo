<?php

// Cairo\Channel where its fibers and its select() cases meet: a channel
// keeps both in C, and these routes are what must come out the same
// whichever of them waits.

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;
use function Cairo\select;
use function Cairo\sleep;

return function ($http): void {
    // Workers that each wait in select() on the same two channels, beside a
    // fiber that waits in recv(): every job is done once.
    $http->get('/chan/edges/pool', function (): Response {
        $jobs = new Channel();
        $quit = new Channel();
        $done = [];
        $workers = [];
        for ($w = 0; $w < 8; $w++) {
            $workers[] = async(static function () use ($jobs, $quit, &$done): int {
                for ($n = 0; ; $n++) {
                    [$key, $job, $ok] = select(['job' => $jobs, 'quit' => $quit]);
                    if ($key === 'quit' || !$ok) {
                        return $n;
                    }
                    $done[] = $job;
                    sleep(0);
                }
            });
        }
        $plain = async(static function () use ($jobs, &$done): int {
            $took = [];
            try {
                while (true) {
                    $took[] = $jobs->recv();
                }
            } catch (Channel\Closed) {
            }
            array_push($done, ...$took);
            return count($took);
        });
        for ($job = 1; $job <= 500; $job++) {
            $jobs->send($job);
        }
        $quit->close();
        $jobs->close();
        $counts = array_map(static fn ($task): int => await($task), [...$workers, $plain]);
        sort($done);
        return Response::json([
            'each_once' => $done === range(1, 500),
            'by_all' => array_sum($counts),
            'nobody_waits' => !$jobs->isClosed() || select([[new Channel(), 1]], 0.0) === [null, null, false],
        ]);
    });

    // What a select() leaves on the channels of the cases that did not go.
    $http->get('/chan/edges/select', function (): Response {
        $out = [];
        $a = new Channel();
        $b = new Channel();
        $task = async(static fn (): array => select(['a' => $a, 'b' => $b]));
        sleep(0);
        $b->send('to b');
        $out['took'] = await($task);
        $out['a_has_no_receiver'] = !$a->trySend('x');

        // One channel in two cases: both wait, the earlier is first in line,
        // and the other is taken off with it.
        $task = async(static fn (): array => select(['first' => $a, 'second' => $a]));
        sleep(0);
        $a->send('once');
        $out['twice'] = [await($task), $a->trySend('x')];

        // A receive and a send on one channel never serve each other.
        $task = async(static fn (): array => select(['recv' => $a, 'send' => [$a, 'mine']]));
        sleep(0);
        $out['both_ways'] = [$a->recv(), await($task), $a->trySend('x'), $a->tryRecv()];

        $out['timeout'] = [select(['a' => $a, 'out' => [$b, 1]], 0.02), $a->trySend('x'), $b->tryRecv()];

        // A value sent by a select() that waited goes to a receiver that came later.
        $task = async(static fn (): array => select(['out' => [$b, ['k' => 'v']]]));
        sleep(0);
        $out['sent'] = [$b->recv(), await($task)];
        return Response::json($out);
    });

    // close() with fibers waiting in recv(), send() and select().
    $http->get('/chan/edges/close', function (): Response {
        $how = static function (callable $wait): string {
            try {
                return json_encode($wait());
            } catch (Channel\Closed $e) {
                return 'Closed: ' . $e->getMessage();
            }
        };
        $in = new Channel();
        $receivers = [
            async(static fn (): string => $how(static fn () => $in->recv())),
            async(static fn (): string => $how(static fn () => select(['in' => $in]))),
            async(static fn (): string => $how(static fn () => iterator_to_array($in, false))),
        ];
        $out = new Channel(1);
        $out->send('buffered');
        $senders = [
            async(static fn (): string => $how(static fn () => $out->send('late'))),
            async(static fn (): string => $how(static fn () => select(['out' => [$out, 'late']]))),
        ];
        sleep(0);
        $in->close();
        $out->close();
        $in->close();
        return Response::json([
            'receivers' => array_map(static fn ($task): string => await($task), $receivers),
            'senders' => array_map(static fn ($task): string => await($task), $senders),
            'drained' => [$out->recv(), $out->tryRecv(), $out->isClosed(), count($out)],
        ]);
    });

    // A fiber that waits in recv() or send() under a context that ends.
    $http->get('/chan/edges/ended', function (Request $req, Context $ctx): Response {
        $out = [];
        $ch = new Channel();
        $under = $ctx->withCancel();
        $waits = static function (callable $wait) use ($under): string {
            try {
                $under->run($wait);
                return 'went on';
            } catch (Context\Canceled) {
                return 'canceled';
            }
        };
        $other = new Channel();
        $tasks = [
            async(static fn (): string => $waits(static fn () => $ch->recv())),
            async(static fn (): string => $waits(static fn () => $other->send('never'))),
        ];
        sleep(0);
        $under->cancel();
        $out['waiting'] = array_map(static fn ($task): string => await($task), $tasks);
        $out['left_nothing'] = [$ch->trySend('x'), $other->tryRecv()];

        // Under a context that has ended: a value that is there is still taken.
        $ready = new Channel(1);
        $ready->send('ready');
        $out['ended_before'] = [
            $under->run(static fn () => $ready->recv()),
            $waits(static fn () => $ready->recv()),
            $under->run(static fn () => $ready->send('room')),
            $waits(static fn () => $ready->send('full')),
        ];

        $done = $under->done();
        $out['done_channel'] = [$done->isClosed(), select(['done' => $done], 0.0), count($done)];
        foreach (['send' => static fn () => $done->send(1), 'close' => static fn () => $done->close()] as $name => $call) {
            try {
                $call();
            } catch (LogicException $e) {
                $out['done_channel'][] = $name . ': ' . $e->getMessage();
            }
        }
        return Response::json($out);
    });

    // A select() that went with one case still has its other cases on
    // their channels until its fiber runs: a channel passes such a case
    // over. The value of that case goes once the select() is off every
    // channel, so its destructor may send on the channel it waited on.
    $http->get('/chan/edges/destructor', function (): Response {
        $ch = new Channel(1);
        $ch->send('first');
        $other = new Channel();
        $selected = async(static fn (): array => select(['over' => [$ch, new class ($ch) {
            public function __construct(private Channel $ch)
            {
            }

            public function __destruct()
            {
                $this->ch->trySend('from the destructor');
            }
        }], 'other' => $other]));
        sleep(0.001);            // the select() waits on both channels
        $other->send('goes');    // it went with this case, and has not run since
        $second = async(static fn () => $ch->send('second'));
        $got = ['took' => $ch->recv(), 'then_holds' => count($ch)];
        $got['selected'] = await($selected);
        await($second);
        $got['next'] = $ch->recv();
        $got['left'] = [count($ch), $ch->tryRecv()];
        return Response::json($got);
    });

    // A value that goes with its channel, whose destructor looks for that
    // channel through a weak reference: the channel is gone for it, not
    // half freed.
    $http->get('/chan/edges/freed', function (): Response {
        $found = [];
        $leaves = static function (Channel $of) use (&$found): object {
            return new class (WeakReference::create($of), $found) {
                /** @param list<bool> $found */
                public function __construct(private WeakReference $channel, private array &$found)
                {
                }

                public function __destruct()
                {
                    $this->found[] = $this->channel->get() !== null;
                }
            };
        };
        $buffered = new Channel(2);
        $buffered->send($leaves($buffered));
        unset($buffered);
        return Response::json(['found' => $found]);
    });

    // The channel as an object: what it holds, and what it refuses.
    $http->get('/chan/edges/object', function (): Response {
        $out = [];
        $refused = static function (callable $call): string {
            try {
                $call();
                return 'allowed';
            } catch (Throwable $e) {
                return $e::class;
            }
        };
        $ch = new Channel(2);
        $out['refused'] = [
            'clone' => $refused(static fn () => clone $ch),
            'serialize' => $refused(static fn () => serialize($ch)),
            'negative' => $refused(static fn () => new Channel(-1)),
        ];

        // A value that leads back to its channel is collected with it.
        $weak = (static function (): WeakReference {
            $loop = new Channel(2);
            $holder = new stdClass();
            $holder->channel = $loop;
            $loop->send($holder);
            return WeakReference::create($holder);
        })();
        gc_collect_cycles();
        $out['cycle_collected'] = $weak->get() === null;

        // The buffer grows with what is in it, not with the capacity.
        $wide = new Channel(PHP_INT_MAX);
        $before = memory_get_usage();
        foreach (range(1, 1000) as $n) {
            $wide->send($n);
        }
        $out['wide'] = [$wide->capacity() === PHP_INT_MAX, count($wide), memory_get_usage() - $before < 65536, iterator_to_array((static function () use ($wide) {
            while ($wide->tryRecv($n)) {
                yield $n;
            }
        })(), false) === range(1, 1000)];

        // What is sent is the value, as an argument is: not a reference to it.
        $list = ['a'];
        $alias = &$list;
        $ch->send($alias);
        $list[] = 'b';
        $object = new stdClass();
        $ch->send($object);
        $out['values'] = [$ch->recv(), $ch->recv() === $object, $ch->capacity(), count($ch)];
        return Response::json($out);
    });
};
