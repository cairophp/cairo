<?php

// Whose a signal is: the program's while it has a handler of its own
// (pcntl_signal()), and Cairo's otherwise. What is done with it, a case each,
// before the server starts or while it runs.

use Cairo\Http\Response;
use Cairo\Http\Server;

use function Cairo\go;

pcntl_async_signals(true);
$handler = static function (int $signal): void {
    echo $signal === SIGTERM ? "handled SIGTERM\n" : "handled SIGUSR1\n";
};
$do = static function () use ($handler): void {
    switch (getenv('DO')) {
        case 'handled':
            pcntl_signal(SIGTERM, $handler);
            pcntl_signal(SIGUSR1, $handler);
            break;
        case 'given back':
            pcntl_signal(SIGTERM, $handler);
            pcntl_signal(SIGTERM, SIG_DFL);
            break;
        case 'ignored':
            pcntl_signal(SIGTERM, SIG_IGN);
            break;
        case 'default':
            pcntl_signal(SIGTERM, SIG_DFL);
            break;
        case 'raised again':       // what a handler does that wants its say and then the usual end
            pcntl_signal(SIGTERM, static function (): void {
                echo "handled SIGTERM\n";
                pcntl_signal(SIGTERM, SIG_DFL);
                posix_kill(posix_getpid(), SIGTERM);
            });
    }
};
if (getenv('WHEN') === 'before') {
    $do();
} else {
    go(static function () use ($do): void {
        Cairo\sleep(0.1);
        $do();
    });
}
$s = new Server(getenv('CAIRO_HTTP'));
$s->get('/', static fn () => Response::text('up'));
$s->get('/slow', static function () {
    sleep(1);
    return Response::text('slow');
});
$s->get('/in-a-request', static function () use ($handler) {
    try {
        return Response::text(json_encode(pcntl_signal(SIGTERM, $handler)));
    } catch (Error $e) {
        return Response::text($e->getMessage());
    }
});
$thread = basename(readlink('/proc/thread-self'));
$s->get('/thread', static fn () => Response::text($thread));
$s->serve();
echo "after serve()\n";
