<?php

// For test/fatal_shutdown_test.go: code of the app that runs while a PHP
// request shuts down after a fatal error. One or two requests wait
// (/wait/...). Another keeps a stream open whose close does something and
// then has a fatal error (/fatal): PHP closes that stream as the request
// shuts down, once the fibers that waited are gone, and what the close does
// meets what those fibers left on the thread.

declare(strict_types=1);

use Cairo\App;
use Cairo\Channel;
use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Sync\Mutex;

use function Cairo\async;
use function Cairo\await;
use function Cairo\select;

/** What the requests of a thread share here, as the statics of a booted app are shared. */
final class Kept
{
    public static int $waiting = 0;
    public static ?Context $context = null;
    public static ?Channel $channel = null;
    public static ?Mutex $mutex = null;
    /** @var resource|null a persistent stream */
    public static $stream = null;
    /** @var resource|null a stream of Late */
    public static $late = null;
    public static string $do = '';
}

/** A stream whose close does Kept::$do and notes what came of it. */
final class Late
{
    /** @var resource|null */
    public $context;

    public function stream_open(string $path, string $mode, int $options, ?string &$opened): bool
    {
        return true;
    }

    public function stream_close(): void
    {
        try {
            $did = self::act();
        } catch (Throwable $e) {
            $did = get_class($e) . ': ' . $e->getMessage();
        }
        file_put_contents((string) getenv('NOTE_FILE'), $did . "\ndone\n");
    }

    private static function act(): string
    {
        switch (Kept::$do) {
            case 'write':
                return 'wrote ' . var_export(fwrite(Kept::$stream, "late\n"), true);
            case 'cancel':
                Kept::$context->cancel();
                return 'canceled';
            case 'send':
                Kept::$channel->send(1);
                return 'sent';
            case 'unlock':
                Kept::$mutex->unlock();   // the lock goes to the wait that is gone
                return Kept::$mutex->tryLock() ? 'locked again' : 'unlocked';
            case 'run':
                return Kept::$context->run(static fn (): string => await(async(
                    static fn (): string => 'began with ' . var_export(error_get_last(), true) . ' ' . json_last_error()
                )));
            case 'task':
                return 'task read ' . await(async(
                    static fn (): int => strlen((string) file_get_contents(__FILE__, false, null, 0, 5))
                ));
            case 'connect':
                $pdo = new PDO('sqlite::memory:', null, null, [PDO::ATTR_PERSISTENT => true]);
                return 'sqlite gave ' . var_export($pdo->query('SELECT 41 + 1')->fetchColumn(), true);
        }
        return 'nothing';
    }
}

/**
 * The server that ?addr names.
 *
 * @return array{string, int}
 */
function server_of(Request $req): array
{
    [$ip, $port] = explode(':', (string) $req->query('addr'));
    return [$ip, (int) $port];
}

$app = new App();
if (extension_loaded('waits')) {
    $app->nonBlocking(['waits'], concurrent: true);
}
$http = $app->http(getenv('CAIRO_HTTP') ?: ':8080');

$http->get('/ok', static fn (): Response => Response::text("ok\n"));

// How many requests are in their wait: each counts just before it.
$http->get('/waiting', static fn (): Response => Response::text((string) Kept::$waiting));

// In a read of a persistent stream, which the thread's requests share.
$http->get('/wait/stream', static function (Request $req): Response {
    Kept::$stream = pfsockopen(...server_of($req));
    Kept::$waiting++;
    return Response::text('read ' . var_export(fread(Kept::$stream, 1), true));
});

// In a sleep under a context that the app keeps; ?error=1 leaves the
// request a last error of each kind first.
$http->get('/wait/context', static function (Request $req, Context $ctx): Response {
    if ($req->query('error') === '1') {
        @file_get_contents(__DIR__ . '/none');
        json_decode('{');
    }
    Kept::$context = $ctx->withCancel();
    Kept::$waiting++;
    Kept::$context->run(static fn () => Cairo\sleep(30.0));
    return Response::text('slept');
});

// On a channel that the app keeps.
$http->get('/wait/channel', static function (): Response {
    Kept::$channel = new Channel();
    Kept::$waiting++;
    return Response::text('got ' . var_export(Kept::$channel->recv(), true));
});

// In a select() with that channel among its cases.
$http->get('/wait/select', static function (): Response {
    Kept::$channel = new Channel();
    Kept::$waiting++;
    return Response::text('got ' . var_export(select(['never' => new Channel(), 'kept' => Kept::$channel]), true));
});

// For a mutex that the request has locked itself.
$http->get('/wait/mutex', static function (): Response {
    Kept::$mutex = new Mutex();
    Kept::$mutex->lock();
    Kept::$waiting++;
    Kept::$mutex->lock();
    return Response::text('locked twice');
});

// In the connect of a persistent connection, to a server that never greets.
$http->get('/wait/connect', static function (Request $req): Response {
    [$ip, $port] = server_of($req);
    Kept::$waiting++;
    new PDO("mysql:host=$ip;port=$port;dbname=app", 'app', 'app', [PDO::ATTR_PERSISTENT => true]);
    return Response::text('connected');
});

// In the free handler of an object of the waits extension, which says
// goodbye to its server and waits for the answer.
$http->get('/wait/free', static function (Request $req): Response {
    $connection = new WaitsFarewell(...server_of($req));
    Kept::$waiting++;
    unset($connection);
    return Response::text('left');
});

$http->get('/fatal', static function (Request $req): Response {
    Kept::$do = (string) $req->query('do');
    stream_wrapper_register('late', Late::class);
    Kept::$late = fopen('late://', 'w');
    require __DIR__ . '/twice.php';
    require __DIR__ . '/twice.php';
    return Response::text('not reached');
});

return $app;
