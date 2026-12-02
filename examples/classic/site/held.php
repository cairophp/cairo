<?php

// Waits of PHP's own past the deadline that CAIRO_TIMEOUT gives: the script
// waits with its thread, as under PHP-FPM, but no longer than the deadline,
// and the thread is free for the next request. With ?fiber the wait is in a
// fiber of the script's own, and with ?run it comes after a derived context
// has come and gone: the deadline is the request's still.

declare(strict_types=1);

$wait = static function (): void {
    if (isset($_GET['read'])) {
        // CAIRO_SILENT_PEER accepts the connection and never writes.
        $peer = stream_socket_client('tcp://' . getenv('CAIRO_SILENT_PEER'));
        fread($peer, 1);
    } else {
        sleep(4);
    }
};
if (isset($_GET['run'])) {
    Cairo\Context::current()->withTimeout(10)->run(static fn () => null);
}
isset($_GET['fiber']) ? (new Fiber($wait))->start() : $wait();
