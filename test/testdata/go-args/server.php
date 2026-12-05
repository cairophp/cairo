<?php

// For TestGoOperationArguments: what PHP values become on their way to a Go
// operation. /args passes each as the `tags` of cache.purge, which takes a
// list of strings, and answers what Go made of it: "ok", or why not.
// For TestGoOperationAnswers: /answers asks for operations that do not
// exist, whose answer is an error with the name in it, of every length
// around the room that a direct call has for a short answer. /apart asks
// the same from many fibers at once, whose answers come as events from
// several goroutines at a time, around the length of a short event.

declare(strict_types=1);

use Cairo\App;
use Cairo\Http\Response;
use Cairo\Internal\Go;

use function Cairo\async;
use function Cairo\await;

enum Tag: string
{
    case News = 'news';
}

final class Tags implements JsonSerializable
{
    /** @return list<string> */
    public function jsonSerialize(): array
    {
        return ['news', 'sport'];
    }
}

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');
$http->get('/answers', function (): Response {
    $wrong = [];
    foreach ([...range(1, 600), 70_000] as $length) {
        $name = str_repeat('x', $length);
        foreach (['callNow', 'call'] as $how) {
            try {
                Go::$how($name, []);
                $wrong[] = "$how $length: no error";
            } catch (RuntimeException $e) {
                if ($e->getMessage() !== 'unknown operation ' . $name) {
                    $wrong[] = "$how $length: " . substr($e->getMessage(), 0, 80);
                }
            }
        }
    }
    return Response::json($wrong);
});
$http->get('/apart', function (): Response {
    $tasks = [];
    for ($fiber = 0; $fiber < 32; $fiber++) {
        $tasks[] = async(function () use ($fiber): array {
            $wrong = [];
            for ($i = 0; $i < 300; $i++) {
                $name = "fiber $fiber call $i " . str_repeat('x', ($fiber * 7 + $i) % 260);
                try {
                    Go::call($name, []);
                    $wrong[] = "$fiber $i: no error";
                } catch (RuntimeException $e) {
                    if ($e->getMessage() !== 'unknown operation ' . $name) {
                        $wrong[] = "$fiber $i: " . substr($e->getMessage(), 0, 80);
                    }
                }
            }
            return $wrong;
        });
    }
    return Response::json(array_merge(...array_map(await(...), $tasks)));
});
$http->get('/args', function (): Response {
    $deep = [];
    for ($i = 0; $i < 70; $i++) {
        $deep = [$deep];
    }
    $self = [];
    $self[] = &$self;
    $memory = fopen('php://memory', 'r');
    $out = [];
    foreach ([
        'list' => ['news', 'sport'],
        'empty' => [],
        'null' => null,
        'not UTF-8' => ["\xff\x00"],
        'enum' => [Tag::News],
        'JsonSerializable' => new Tags(),
        'string keys' => ['a' => 'news'],
        'keys out of order' => [1 => 'news', 0 => 'sport'],
        'stdClass' => (object) ['a' => 'news'],
        'int' => 7,
        'float' => 1.5,
        'bool' => true,
        'string' => 'news',
        'resource' => $memory,
        'too deep' => $deep,
        'holds itself' => $self,
    ] as $name => $tags) {
        try {
            Go::callNow('cache.purge', ['tags' => $tags]);
            $out[$name] = 'ok';
        } catch (Throwable $e) {
            $out[$name] = $e::class . ': ' . $e->getMessage();
        }
    }
    fclose($memory);
    return Response::json($out);
});

return $app;
