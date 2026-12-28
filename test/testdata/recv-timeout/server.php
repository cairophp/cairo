<?php

// gRPC methods that receive in ways which could lose a message: with a
// time limit about as long as the pause between two messages, so that many
// a limit passes as a message arrives, and with two tasks on one stream.

declare(strict_types=1);

use Cairo\App;
use Cairo\Channel;
use Cairo\Context;
use Cairo\Grpc\Client;
use Cairo\Grpc\ServerStream;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Sync\WaitGroup;

use function Cairo\go;

const PAUSE = 0.0007;

final class Numbers
{
    /** @return array{received: int, timeouts: int} */
    public function Impatient(ServerStream $stream, Context $ctx): array
    {
        $report = ['received' => 0, 'timeouts' => 0];
        while (true) {
            $limit = $ctx->withTimeout(PAUSE + random_int(-100, 200) / 1e6);
            try {
                if ($limit->run(fn () => $stream->recv()) === null) {
                    return $report;
                }
                $report['received']++;
            } catch (Context\DeadlineExceeded) {
                $report['timeouts']++;
            }
        }
    }

    /** @return array{received: int} */
    public function Shared(ServerStream $stream): array
    {
        $received = 0;
        $tasks = new WaitGroup();
        for ($i = 0; $i < 2; $i++) {
            $tasks->go(function () use ($stream, &$received): void {
                while ($stream->recv() !== null) {
                    $received++;
                    Cairo\sleep(PAUSE / 4); // the other task's turn, with numbers left
                }
            });
        }
        $tasks->wait();
        return ['received' => $received];
    }
}

$grpc = (string) getenv('NUMBERS_GRPC');
$app = new App();
$app->grpc($grpc)->proto(__DIR__ . '/numbers.proto')->service('numbers.Numbers', new Numbers());
// Sends count numbers on each of as many streams, a few (burst) at a time,
// and adds up the reports.
$app->http((string) getenv('CAIRO_HTTP'))->get('/{method}', function (Request $req) use ($grpc): Response {
    $method = 'numbers.Numbers/' . $req->param('method');
    [$streams, $count, $burst] = array_map(fn ($name) => (int) $req->query($name), ['streams', 'count', 'burst']);
    $client = new Client($grpc, ['protos' => [__DIR__ . '/numbers.proto']]);
    $reports = new Channel($streams);
    for ($i = 0; $i < $streams; $i++) {
        go(function () use ($client, $method, $count, $burst, $reports): void {
            $stream = $client->stream($method);
            for ($n = 1; $n <= $count; $n++) {
                $stream->send(['n' => $n]);
                if ($n % $burst === 0) {
                    Cairo\sleep(PAUSE);
                }
            }
            $reports->send($stream->closeAndRecv());
        });
    }
    $sum = ['received' => 0, 'timeouts' => 0];
    for ($i = 0; $i < $streams; $i++) {
        $report = $reports->recv();
        $sum['received'] += (int) ($report['received'] ?? 0);
        $sum['timeouts'] += (int) ($report['timeouts'] ?? 0);
    }
    return Response::json($sum);
});

return $app;
