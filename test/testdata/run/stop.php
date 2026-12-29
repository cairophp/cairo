<?php

// How a program ends, a case each.

use Cairo\Channel;
use Cairo\Http\Response;
use Cairo\Http\Server;
use Cairo\Sync\WaitGroup;

use function Cairo\go;

$s = new Server(getenv('CAIRO_HTTP'));
$s->get('/', fn () => Response::text('up'));
$s->get('/slow', function () {
    sleep(1);
    return Response::text('slow');
});
switch ($argv[1]) {
    case 'after serve':        // the code after the file's own serve() runs, and may wait
        $s->serve();
        Cairo\sleep(0.2);
        echo "cleaned\n";
        break;
    case 'wait group':         // so does what follows a wait that the servers' end is the end of
        $wg = new WaitGroup();
        $wg->go(fn () => $s->serve());
        $wg->wait();
        Cairo\sleep(0.2);
        echo "cleaned\n";
        break;
    case 'for ever':           // a wait that nothing ends: ended with the servers
        go(fn () => $s->serve());
        try {
            (new Channel())->recv();
        } finally {
            echo "canceled\n";
        }
        break;
    case 'sleeping':
        go(fn () => $s->serve());
        while (true) {
            sleep(1000);
        }
    case 'exit':
        $s->serve();
        exit(3);
    case 'task fails':
        go(function () {
            Cairo\sleep(0.4);
            throw new RuntimeException('the worker broke');
        });
        $s->serve();
        break;
    case 'task exits':         // the end of the program, and nothing of the file goes on
        go(function () {
            Cairo\sleep(0.4);
            exit(4);
        });
        $s->serve();
        echo "not here\n";
        break;
    case 'file throws':
        go(fn () => $s->serve());
        Cairo\sleep(0.4);
        throw new RuntimeException('the file broke');
    case 'ends':               // the end of the file is the end of the program, as in Go
        go(fn () => $s->serve());
        Cairo\sleep(0.4);
        echo "ended\n";
}
