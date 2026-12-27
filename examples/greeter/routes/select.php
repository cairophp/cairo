<?php

// select() by itself: which case goes when several can, what it refuses,
// and a wait that is the fiber's alone.

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\go;
use function Cairo\select;
use function Cairo\sleep;

return function ($http): void {
    // Two cases that can both go: each is taken about as often, and the
    // order comes from no sequence of the script's own.
    $http->get('/select/fair', function (): Response {
        $a = new Channel(400);
        $b = new Channel(400);
        for ($i = 0; $i < 400; $i++) {
            $a->send($i);
            $b->send($i);
        }
        mt_srand(7);
        $expected = [mt_rand(), mt_rand()];
        mt_srand(7);
        $rolled = [mt_rand()];
        $took = ['a' => 0, 'b' => 0];
        for ($i = 0; $i < 400; $i++) {
            $took[select(['a' => $a, 'b' => $b])[0]]++;
        }
        $rolled[] = mt_rand();
        return Response::json([
            'both' => $took['a'] >= 120 && $took['b'] >= 120,
            'all' => $took['a'] + $took['b'],
            'own_sequence' => $rolled === $expected,
        ]);
    });

    // What is no case, by its key.
    $http->get('/select/refused', function (): Response {
        $ch = new Channel(1);
        $said = [];
        $tries = [
            'no cases' => static fn () => select([]),
            'a string' => static fn () => select(['job' => 'not a channel']),
            'a number' => static fn () => select([$ch, 7 => new stdClass()]),
            'three' => static fn () => select(['out' => [$ch, 1, 2]]),
            'named' => static fn () => select(['out' => ['to' => $ch, 'value' => 1]]),
            'value first' => static fn () => select(['out' => [1, $ch]]),
        ];
        foreach ($tries as $name => $try) {
            try {
                $try();
                $said[$name] = 'taken';
            } catch (InvalidArgumentException $e) {
                $said[$name] = $e->getMessage();
            }
        }
        // Nothing was sent or received on the way to a refusal.
        $said['untouched'] = count($ch);
        return Response::json($said);
    });

    // A select() that waits for its time, with a number as its key, and one
    // with no case at all, which is a sleep.
    $http->get('/select/wait', function (Request $req): Response {
        $seconds = (float) ($req->query['s'] ?? '1');
        $start = hrtime(true);
        $nothing = select([], $seconds / 2);
        $timeout = select([5 => new Channel(), 'out' => [new Channel(), 'nobody takes it']], $seconds / 2);
        return Response::json([
            'nothing' => $nothing,
            'timeout' => $timeout,
            'waited' => (hrtime(true) - $start) / 1e9 >= $seconds * 0.95,
        ]);
    });

    // Cases that are references: what code makes of the variables while
    // the select() waits is not the select()'s, which holds the channels
    // and the value that it began with.
    $http->get('/select/held', function (): Response {
        $gone = new Channel();
        $out = new Channel();
        $value = 'began with';
        $reader = $out;
        $got = new Channel(1);
        go(static function () use (&$gone, &$out, &$value, $reader, $got): void {
            sleep(0.01);
            $gone = null; // the channel's last variable
            $out = null;
            $value = 'changed';
            gc_collect_cycles();
            $got->send($reader->recv());
        });
        $first = select(['gone' => &$gone, 'out' => [&$out, &$value]], 1.0);
        $gone = new Channel();
        go(static function () use (&$gone): void {
            sleep(0.01);
            $gone = null;
        });
        $second = select(['gone' => &$gone], 0.05);
        return Response::json(['first' => $first, 'received' => $got->recv(), 'second' => $second]);
    });

    // The done() channel of a context with a deadline closes with nobody
    // to say so: the select() looks again then, well before its own time.
    $http->get('/select/done', function (Request $req, Context $ctx): Response {
        $start = hrtime(true);
        $soon = $ctx->withTimeout(0.05);
        $later = $ctx->withTimeout(0.2);
        $first = select(['never' => new Channel(), 'later' => $later->done(), 'soon' => $soon->done()], 5.0);
        $second = select(['never' => new Channel(), 'later' => $later->done()], 5.0);
        return Response::json([
            'first' => $first,
            'second' => $second,
            'in_time' => (hrtime(true) - $start) / 1e9 < 1.0,
        ]);
    });
};
