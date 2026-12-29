<?php

// Datadog's tracer (the ddtrace extension) in fiber mode: with the extension
// loaded, each request has its own trace and the tasks it starts are in it,
// with nothing written here for that. /who says what the tracer has for the
// request and for three of its tasks, which wait side by side with those of
// the other requests on the thread. A gRPC call has its own trace the same
// way (SayHello of the greeter's proto answers with what /who does, as
// JSON text), and so does a call of the handler datadog.who from Go
// (cairo.Call()).
//
//   cairo run examples/datadog/server.php     (php.ini: extension=ddtrace)
//   curl localhost:8080/who/7
//   grpcurl -plaintext -import-path examples/greeter/proto -proto helloworld.proto \
//       -d '{"name": "7"}' localhost:9090 helloworld.Greeter/SayHello

declare(strict_types=1);

use Cairo\Channel;
use Cairo\Config;
use Cairo\Context;
use Cairo\Grpc;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

use function Cairo\async;
use function Cairo\await;
use function Cairo\go;
use function Cairo\handle;
use function Cairo\sleep;

if (!extension_loaded('ddtrace')) {
    fwrite(STDERR, "examples/datadog needs the ddtrace extension\n");
    exit(1);
}

/** @return array{trace: string, root: ?string} what the tracer has where this runs */
function traced(): array
{
    return ['trace' => \DDTrace\logs_correlation_trace_id(), 'root' => \DDTrace\root_span()?->name];
}

/**
 * What the tracer has for the code that runs, before and after a wait, and
 * for three tasks that it starts.
 *
 * @return array<string, mixed>
 */
function who(string $id): array
{
    $before = traced();
    $tasks = [];
    for ($i = 0; $i < 2; $i++) {
        $tasks[] = async(static function () use ($i): array {
            sleep(0.05);
            $span = \DDTrace\start_span();
            $span->name = "task.$i";
            sleep(0.05);
            $seen = traced();
            \DDTrace\close_span();
            return $seen;
        });
    }
    // And a task of go(), which answers on a channel.
    $seen = new Channel(1);
    go(static function () use ($seen): void {
        sleep(0.05);
        $span = \DDTrace\start_span();
        $span->name = 'task.go';
        sleep(0.05);
        $seen->send(traced());
        \DDTrace\close_span();
    });
    sleep(0.1);
    return [
        'id' => $id,
        'before' => $before,
        'after' => traced(),
        'resource' => \DDTrace\root_span()?->resource,
        'tasks' => [...array_map(static fn ($task) => await($task), $tasks), $seen->recv()],
    ];
}

final class Greeter
{
    /**
     * @param array{name?: string} $request
     * @return array{message: string}
     */
    public function SayHello(array $request, Context $ctx): array
    {
        return ['message' => json_encode(who($request['name'] ?? ''), JSON_THROW_ON_ERROR)];
    }
}

Config::threads(1);
$http = new Server(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/who/{id}', fn (Request $req): Response => Response::json(who($req->param('id'))));

$grpc = new Grpc\Server(getenv('CAIRO_GRPC') ?: ':9090');
$grpc->proto(__DIR__ . '/../greeter/proto/helloworld.proto')
    ->service('helloworld.Greeter', Greeter::class);

handle('datadog.who', fn (array $args): array => who((string) ($args['id'] ?? '')));

go(fn () => $grpc->serve());
$http->serve();
