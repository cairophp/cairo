<?php

// A program that stops its servers itself (Cairo\Signal, shutdown()), a case
// each. The first server answers a request for a second, the other is there
// beside it.

use Cairo\Channel;
use Cairo\Context;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Signal;

use function Cairo\go;

$first = new Server(getenv('CAIRO_HTTP'));
$first->get('/', static fn () => Response::text('up'));
$first->get('/slow', static function () {
    error_log('a slow page');
    sleep(1);
    return Response::text('slow');
});
$ask = Channel::named('ask', 1);
$first->get('/stop', static function () use ($ask) {
    $ask->send('a request');
    return Response::text('stopping');
});
$first->get('/refused', static function () {
    try {
        Signal::notify(new Channel(1), Signal::TERM);
    } catch (LogicException $e) {
        return Response::text($e->getMessage());
    }
    return Response::text('allowed');
});
$second = new Server(getenv('SECOND'));
$second->get('/', static fn () => Response::text('up'));

$stop = new Channel(4);
$took = static fn (float $from): string => round(microtime(true) - $from) . " s\n";

switch (getenv('DO')) {
    case 'main waits':
        Signal::notify($stop, Signal::TERM);
        go(static fn () => $first->serve());
        go(static fn () => $second->serve());
        echo $stop->recv()->name, "\n";
        $from = microtime(true);
        $first->shutdown();
        echo 'the first took ', $took($from);
        echo 'the second is ', file_get_contents('http://' . getenv('SECOND') . '/'), "\n";
        $second->shutdown();
        $second->shutdown();
        break;
    case 'a task waits':
        Signal::notify($stop, Signal::USR1, Signal::TERM, Signal::TERM);
        Signal::notify($all = new Channel(4), Signal::TERM);
        go(static function () use ($stop, $first): void {
            foreach ($stop as $signal) {
                echo $signal->name, "\n";
                $signal === Signal::TERM && $first->shutdown();
            }
        });
        go(static fn () => $second->serve());
        $first->serve();
        echo 'also ', $all->recv()->name, "\n";
        break;
    case 'a request asks':
        go(static function () use ($ask, $first): void {
            echo $ask->recv(), "\n";
            $first->shutdown();
        });
        $first->serve();
        break;
    case 'the wait ends':
        Signal::notify($stop, Signal::TERM);
        go(static fn () => $first->serve());
        $stop->recv();
        try {
            Context::current()->withTimeout(0.2)->run(static fn () => $first->shutdown());
        } catch (Context\DeadlineExceeded) {
            echo "not yet\n";
        }
        $from = microtime(true);
        $first->shutdown();
        echo 'the rest took ', $took($from);
        break;
    case 'before serve':
        $second->shutdown();
        go(static function () use ($first, $second): void {
            $second->serve();
            echo "the second never listened\n";
            Cairo\sleep(0.5);
            $first->shutdown();
        });
        $first->serve();
        break;
    case 'nobody listens':
        Signal::notify($stop, Signal::TERM);
        $stop->close();
        Signal::notify($full = new Channel(1), Signal::TERM);
        Signal::notify(new Channel(), Signal::TERM);
        $full->send('full');
        go(static function () use ($first): void {
            Cairo\sleep(1);
            $first->shutdown();
        });
        $first->serve();
        echo $full->recv(), "\n";
}
echo "the end\n";
