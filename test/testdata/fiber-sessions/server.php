<?php

// PHP's sessions of requests that run side by side on one PHP thread.

declare(strict_types=1);

use Cairo\Context;
use Cairo\Http\Request;
use Cairo\Http\Server;
use Cairo\Middleware;

use function Cairo\async;
use function Cairo\await;
use function Cairo\go;

/** What the files hold is not what the app wrote: a handler that goes on to PHP's own. */
final class Turned extends SessionHandler
{
    public function read(string $id): string|false
    {
        try {
            return strrev((string) parent::read($id));
        } catch (Context\ContextException $e) {   // the wait for the lock ended
            $file = session_save_path() . "/sess_$id";
            $open = array_filter(scandir('/proc/self/fd'), fn (string $fd): bool => @readlink("/proc/self/fd/$fd") === $file);
            error_log('gave up, open: ' . count($open));
            throw $e;
        }
    }

    public function write(string $id, string $data): bool
    {
        return parent::write($id, strrev($data));
    }
}

if (getenv('TURNED')) {
    session_set_save_handler(new Turned());
}

$http = new Server((string) getenv('CAIRO_HTTP'));
$http->use(Middleware::timeout((float) (getenv('DEADLINE') ?: 10)));

/**
 * The visitor's page number n, which holds the session for ms. A deadline
 * stops code at a jump or after a call: a page that counted has said so.
 */
$http->get('/visit', function (): string {
    session_start();
    $id = session_id();
    $n = ($_SESSION['n'] ?? 0) + 1;
    $_SESSION['n'] = $n;
    error_log("counted $id");
    usleep(1000 * (int) ($_GET['ms'] ?? 0));
    return session_id() . ' ' . $_SESSION['n'];
});
$http->get('/plain', fn (): string => 'plain');
/** The same page with a save handler that only this request sets. */
$http->get('/turned', function (): string {
    session_set_save_handler(new Turned());
    session_start();
    $_SESSION['n'] = ($_SESSION['n'] ?? 0) + 1;
    usleep(1000 * (int) ($_GET['ms'] ?? 0));
    return session_id() . ' ' . $_SESSION['n'];
});

/** All that a request can see of a session, before one is started. */
$http->get('/clean', fn (): array => [
    $_SESSION ?? null, session_id(), session_status() === PHP_SESSION_NONE, session_name(),
    session_get_cookie_params()['lifetime'], session_module_name(), session_cache_limiter(), ini_get('session.gc_maxlifetime'),
]);
$http->get('/settings', function (): array {
    session_name('OTHER');
    session_set_cookie_params(77);
    session_cache_limiter('public');
    ini_set('session.gc_maxlifetime', '99');
    ini_set('session.name', 'THIRD');
    ini_restore('session.name');
    session_name('OTHER');
    usleep(200_000);
    session_start();
    $_SESSION['a'] = 1;
    usleep(100_000);
    return [session_name(), session_get_cookie_params()['lifetime'], ini_get('session.gc_maxlifetime'), session_cache_limiter()];
});
$http->get('/unstarted', function (): array {
    $_SESSION['secret'] = 'x';
    usleep(300_000);
    return $_SESSION;
});
$http->get('/unset', function (): array {
    unset($GLOBALS['_SESSION']);
    usleep(50_000);
    session_start();
    $_SESSION['a'] = 1;
    unset($GLOBALS['_SESSION']);
    usleep(50_000);
    return $_SESSION ?? ['gone'];
});

$http->get('/renew', function (): array {
    session_start();
    $old = session_id();
    $_SESSION['renewed'] = true;
    session_regenerate_id(true);
    return [$old, session_id(), $_SESSION['n'] ?? 0];
});
$http->get('/destroy', function (): bool {
    session_start();
    return session_destroy() && session_status() === PHP_SESSION_NONE;
});

/** The answer is out, and the session is written once more. */
$http->get('/after', function (): void {
    session_start();
    $_SESSION['n'] = 10;
    echo session_id();
    fastcgi_finish_request();
    session_start();
    $_SESSION['n'] = 20;
    usleep(100_000);
});

/** Two tasks of one request in the session module at once. */
$http->get('/two', function (): string {
    $one = async(static fn () => session_start());
    usleep(20_000);
    try {
        session_start();
        $two = 'started';
    } catch (RuntimeException $e) {
        $two = $e->getMessage();
    }
    return json_encode([$two, await($one), session_id() !== '']);
});

/** A task is inside session_start() as its request ends, and goes on after it. */
$http->get('/late', function (): string {
    $goesOn = isset($_GET['on']);
    go(static function () use ($goesOn): void {
        try {
            $start = static fn () => session_start();
            $goesOn ? Context::current()->withoutCancel(5)->run($start) : $start();
            error_log('late: started, ' . session_id());
        } catch (Throwable $e) {
            error_log('late: ' . $e::class . ', ' . $e->getMessage() . ', open: ' . var_export(session_status() === PHP_SESSION_ACTIVE, true));
        }
    });
    usleep(20_000);
    return 'late';
});

$http->get('/broken', function (): void {
    session_start();
    $_SESSION['n'] = 100;
    usleep(100_000);
    eval('final class Broken { abstract function f(); }');   // ends the thread's PHP request
});
$http->get('/thrown', function (): void {
    session_start();
    $_SESSION['n'] = 50;
    throw new RuntimeException('after a change');
});
$http->get('/exit', function (): never {
    session_start();
    $_SESSION['n'] = 60;
    exit('bye');
});

$http->serve();
