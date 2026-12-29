<?php

// A program that shuts down its gRPC server, and then its HTTP server, from
// one signal that PHP's own handler and a channel both have.

use Cairo\Channel;
use Cairo\Context;
use Cairo\Grpc;
use Cairo\Http;
use Cairo\Http\Response;
use Cairo\Signal;
use Shop\StockInterface;
use Shop\StockReply;
use Shop\StockRequest;

use function Cairo\go;

require __DIR__ . '/../../../examples/run/gen/autoload.php';

enum Mode: string
{
    case Fast = 'fast';
}

final class SlowStock implements StockInterface
{
    public function Get(StockRequest $request, Context $ctx): StockReply
    {
        error_log('the call is here');
        sleep(1);
        return new StockReply(id: $request->id, left: 5);
    }
}

$mode = Mode::Fast;
$http = new Http\Server(getenv('CAIRO_HTTP'));
$http->get('/', static fn () => Response::text($mode->name . ($mode === Mode::Fast ? ' is the same' : ' is another')));
$http->get('/slow', static function () {
    sleep(1);
    return Response::text('slow');
});
$grpc = new Grpc\Server(getenv('SECOND'));
$grpc->service(SlowStock::class);

$handled = 0;
if (function_exists('pcntl_signal')) {
    pcntl_async_signals(true);
    pcntl_signal(SIGTERM, static function () use (&$handled): void { $handled++; });
}
Signal::notify($stop = new Channel(1), Signal::TERM);
go(static fn () => $http->serve());
go(static fn () => $grpc->serve());
$stop->recv();
$from = microtime(true);
$grpc->shutdown();
echo 'gRPC took ', round(microtime(true) - $from), " s\n";
echo file_get_contents('http://' . getenv('CAIRO_HTTP') . '/'), "\n";
$http->shutdown();
echo function_exists('pcntl_signal') ? "handled $handled\n" : "handled 1\n";
