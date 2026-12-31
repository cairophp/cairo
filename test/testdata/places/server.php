<?php

// Functions of PHP's that keep something for their next call: each request
// calls one, lets the others run (it waits, or computes past its slice) and
// calls it again. {who} is in everything that it hands to PHP.

declare(strict_types=1);

use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

use function Cairo\sleep;

set_error_handler(static function (int $level, string $message): bool {
    if (str_starts_with($message, 'slow ')) {
        sleep(0.05);
    }
    $GLOBALS['app'][] = $message;
    return true;
});

function compute(float $seconds): void
{
    for ($end = hrtime(true) + (int) ($seconds * 1e9); hrtime(true) < $end;) {
        md5('x');
    }
}

/** @param Closure(): void $between */
function cut(string $who, Closure $between): string
{
    $words = [];
    for ($word = strtok("$who-1 $who-2 $who-3 $who-4", ' '); $word !== false; $word = strtok(' ')) {
        $words[] = $word;
        $between();
    }
    return implode(' ', $words);
}

$own = (string) getenv('CAIRO_HTTP');
$http = new Server($own);
$http->get('/strtok/{who}', fn (Request $r): string => cut($r->param('who'), static fn () => sleep(0.01)));
$http->get('/sliced/{who}', fn (Request $r): string => cut($r->param('who'), static fn () => compute(0.008)));
$http->get('/begun/{who}', fn (Request $r): string => (string) strtok($r->param('who') . '-1 secret', ' '));
$http->get('/goes-on', fn (): string => var_export(strtok(' '), true));

$http->get('/header/{who}', fn (Request $r): Response => new Response(200, ['X-Who' => $r->param('who')], 'ok'));
$http->get('/headers/{who}', function (Request $r) use ($own): string {
    file_get_contents("http://$own/header/" . $r->param('who'));
    sleep(0.03);
    return implode(preg_grep('/^X-Who/', http_get_last_response_headers() ?? []));
});
$http->get('/headers-left', fn (): string => function_exists('http_get_last_response_headers')
    ? var_export(http_get_last_response_headers(), true) : 'not in this PHP');

$http->get('/form/{who}', function (Request $r): void {
    output_add_rewrite_var('token', $r->param('who'));
    sleep(0.02);
    echo '<form action="p.php"></form>';
});

$http->get('/readdir/{who}', function (Request $r): string {
    opendir(getenv('DIRECTORIES') . '/' . $r->param('who'));
    sleep(0.02);
    $names = [];
    while (($name = readdir()) !== false) {
        $names[] = $name;
    }
    closedir();
    return implode(array_diff($names, ['.', '..']));
});

$http->get('/file', fn (): string => var_export(is_file((string) getenv('FLAG')), true));

$http->get('/seed/{who}', function (Request $r): string {
    mt_srand((int) $r->param('who'));
    $numbers = [];
    for ($i = 0; $i < 3; $i++) {
        $numbers[] = mt_rand();
        sleep(0.01);
    }
    return implode(' ', $numbers);
});
$http->get('/random', fn (): string => (string) mt_rand());

$http->get('/search/{who}', function (Request $r): string {
    try {
        @mb_ereg_search_init($r->param('who') . '-1 ' . $r->param('who') . '-2', '\S+');
        $found = [];
        while ($match = @mb_ereg_search_regs()) {
            $found[] = $match[0];
            sleep(0.01);
        }
        return implode(' ', $found);
    } catch (RuntimeException $e) {
        return 'refused';
    }
});

// Its own error handler around code that waits.
$http->get('/handler/{who}', function (Request $r): string {
    $who = $r->param('who');
    $caught = [];
    set_error_handler(function (int $level, string $message) use (&$caught, $who): bool {
        $caught[] = "$who:$message";
        return true;
    });
    for ($i = 1; $i <= 3; $i++) {
        sleep($i * ($who === 'a' ? 0.005 : 0.007));
        trigger_error("$who$i");
        compute(0.006);
    }
    restore_error_handler();
    trigger_error("app $who");
    return implode(' ', $caught);
});
// So many handlers, one over the other, with a wait at each step up and down:
// each error belongs to the handler that is on top then.
$http->get('/nested/{who}/{depth}', function (Request $r): string {
    [$who, $depth] = [$r->param('who'), (int) $r->param('depth')];
    $caught = [];
    for ($i = 1; $i <= $depth; $i++) {
        set_error_handler(function (int $level, string $message) use (&$caught, $who, $i): bool {
            $caught[] = "$who$i:$message";
            return true;
        });
        sleep(0.002);
    }
    for (; $depth > 0; $depth--) {
        trigger_error("$who$depth");
        restore_error_handler();
        sleep(0.002);
    }
    trigger_error("app $who");
    return implode(' ', $caught);
});
$http->get('/slow-error', function (): string {
    trigger_error('slow 1');
    return 'ok';
});
$http->get('/silent', function (): string {
    set_error_handler(static fn (): bool => true);
    sleep(0.08);
    trigger_error('nobody reads this');
    restore_error_handler();
    trigger_error('after');
    return 'ok';
});
$http->get('/error', function (): string {
    trigger_error('plain');
    return 'ok';
});
$http->get('/sets', function (): string {
    set_error_handler(static function (int $level, string $message): bool {
        $GLOBALS['app'][] = "new $message";
        return true;
    });
    return 'ok';
});
$http->get('/app', function (): string {
    [$errors, $GLOBALS['app']] = [$GLOBALS['app'] ?? [], []];
    sort($errors);
    return implode(', ', $errors);
});
$http->serve();
