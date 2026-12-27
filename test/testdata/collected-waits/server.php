<?php

declare(strict_types=1);

// Destructors that wait, in objects that only PHP's collector frees.

use Cairo\App;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;

/** An object in a cycle, whose destructor waits as $kind says. */
final class Collected
{
    private self $cycle;

    /** What the last destructor did. */
    public static string $said = '';

    public function __construct(private readonly string $kind, private readonly string $peer)
    {
        $this->cycle = $this;
    }

    public function __destruct()
    {
        try {
            self::$said = $this->wait();
        } catch (Throwable $e) {
            self::$said = $e::class;
        }
    }

    private function wait(): string
    {
        switch ($this->kind) {
            case 'sleep':
                usleep(20_000);
                return 'slept';
            case 'long':
                sleep(30);
                return 'slept';
            case 'stream':
                $conn = stream_socket_client('tcp://' . $this->peer, $code, $why, 5.0);
                return 'read ' . json_encode(fread($conn, 5));
            case 'pipe':
                $pipe = popen('sleep 0.05; echo late', 'r');
                $read = fread($pipe, 4);
                pclose($pipe);
                return 'read ' . json_encode($read);
            case 'pair':
                [$here, $there] = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0);
                stream_set_timeout($here, 0, 20_000);
                return 'read ' . json_encode(fread($here, 1));
            case 'name':
                return 'found ' . gethostbyname('localhost');
        }
        return 'nothing';
    }
}

$app = new App();
$http = $app->http(getenv('CAIRO_HTTP') ?: '127.0.0.1:8080');

$http->get('/ping', static fn (): Response => Response::text('pong'));

// Leaves an object for the collector and has it collect at once.
$http->get('/collect', static function (Request $req, Context $ctx): Response {
    Collected::$said = '';
    new Collected($req->query('kind') ?? '', $req->query('peer') ?? '');
    gc_collect_cycles();
    return Response::text(Collected::$said);
});

// The same under a context of a tenth of a second.
$http->get('/collect/short', static function (Request $req, Context $ctx): Response {
    Collected::$said = '';
    new Collected($req->query('kind') ?? '', '');
    $ctx->withTimeout(0.1)->run(static fn (): int => gc_collect_cycles());
    return Response::text(Collected::$said);
});

return $app;
