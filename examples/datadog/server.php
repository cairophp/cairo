<?php

// Datadog's tracer (the ddtrace extension) in fiber mode: with the extension
// loaded, each request has its own trace and the tasks it starts are in it,
// with nothing written here for that. /who says what the tracer has for the
// request and for two of its tasks, which wait side by side with those of
// the other requests on the thread.
//
//   cairo serve examples/datadog/server.php     (php.ini: extension=ddtrace)
//   curl localhost:8080/who/7

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Request;
use Cairo\Http\Response;

use function Cairo\async;
use function Cairo\await;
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

$app = new App();
$app->threads(1);
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/who/{id}', function (Request $req): Response {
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
    sleep(0.1);
    return Response::json([
        'id' => $req->param('id'),
        'before' => $before,
        'after' => traced(),
        'resource' => \DDTrace\root_span()?->resource,
        'tasks' => array_map(static fn ($task) => await($task), $tasks),
    ]);
});

return $app;
