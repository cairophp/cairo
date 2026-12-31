<?php

// Every way that code can come to a superglobal first: in fiber mode a
// request's are built there (internal/sapi/superglobals.h). Each route takes
// one of them in a request that has used none before. superglobals_test.go
// asks for each in every mode, and all have to answer the same.

declare(strict_types=1);

use Cairo\Context;

use function Cairo\async;
use function Cairo\await;
use function Cairo\sleep;

require __DIR__ . '/in_namespace.php';

final class Reader
{
    public static function get(string $name): mixed
    {
        return $_GET[$name] ?? null;
    }

    public function __get(string $name): mixed
    {
        return $_SERVER[$name];
    }
}

function first(array &$of): mixed
{
    return array_shift($of);
}

function pairs(): Generator
{
    yield from $_GET;
}

function of(string $name): array
{
    return $GLOBALS[$name];
}

$byReference = 'first';
$ways = [
    'read' => fn () => $_GET['a'],
    'whole' => function () { $get = $_GET; return $get; },
    'isset' => fn () => [isset($_GET['a']), isset($_GET['z']), isset($_GET), empty($_GET['a']), empty($_GET)],
    'coalesce' => fn () => [$_GET['a'] ?? 'none', $_GET['z'] ?? 'none', $_GET ?? 'none'],
    'assign-coalesce' => function () { $_GET['a'] ??= 'new'; $_GET['z'] ??= 'new'; return $_GET; },
    'write' => function () { $_GET['z'] = 1; return $_GET; },
    'append' => function () { $_GET[] = 1; return $_GET; },
    'operator' => function () { $_GET['a'] .= '!'; return $_GET; },
    'increment' => function () { $_GET['b']++; return $_GET; },
    'replace' => function () { $_GET = ['only' => 1]; return $_GET; },
    'plus' => function () { $_GET += ['z' => 1]; return $_GET; },
    'unset-key' => function () { unset($_GET['a']); return $_GET; },
    'unset' => function () { unset($_GET); return [isset($_GET), $_GET ?? 'none']; },
    'reference' => function () { $all = &$_GET; $all['z'] = 1; return $_GET; },
    'reference-key' => function () { $a = &$_GET['a']; $a = 'changed'; return $_GET; },
    'by-reference' => fn () => [first($_GET), $_GET],
    'by-reference-late' => fn () => [$byReference($_GET), $_GET],
    'internal-by-reference' => fn () => [array_pop($_GET), $_GET],
    'by-value' => fn () => count($_GET),
    'foreach' => function () { $of = []; foreach ($_GET as $k => $v) { $of[] = "$k=$v"; } return $of; },
    'foreach-reference' => function () { foreach ($_GET as &$v) { $v .= '!'; } unset($v); return $_GET; },
    'foreach-into' => function () { foreach ([1, 2] as $_GET['z']); return $_GET; },
    'list' => function () { ['a' => $a, 'b' => $b] = $_GET; return [$a, $b]; },
    'list-into' => function () { [$_GET['a'], $_GET['z']] = [1, 2]; return $_GET; },
    'spread' => fn () => [...$_GET, ...['c' => 3]],
    'string' => fn () => "$_GET[a]{$_GET['b']}",
    'heredoc' => fn () => <<<TEXT
        a is {$_GET['a']}
        TEXT,
    'match' => fn () => match ($_GET['a']) { '1' => 'one', default => 'other' },
    'nested' => fn () => (fn () => (static fn () => $_GET['a'])())(),
    'generator' => fn () => iterator_to_array(pairs()),
    'static-method' => fn () => Reader::get('a'),
    'magic' => fn () => (new Reader())->REQUEST_METHOD,
    'hook' => fn () => PHP_VERSION_ID < 80400 ? '1' : eval('return (new class { public string $a { get => $_GET["a"]; } })->a;'),
    'variable-name' => fn () => ${'_GET'}['a'],
    'namespace' => fn () => Inside\a(),
    'eval' => fn () => eval('return $_GET["a"];'),
    'include' => fn () => require __DIR__ . '/included.php',
    'globals' => fn () => $GLOBALS['_GET']['a'],
    'globals-isset' => fn () => [isset($GLOBALS['_GET']['a']), isset($GLOBALS['_GET']), isset($GLOBALS['none'])],
    'globals-write' => function () { $GLOBALS['_GET']['z'] = 1; return $_GET; },
    'globals-unset' => function () { unset($GLOBALS['_GET']['a']); return $_GET; },
    'globals-by-name' => fn () => of('_GET'),
    'globals-by-name-isset' => function () { $name = '_GET'; return isset($GLOBALS[$name]['a']); },
    'globals-foreach' => function () { foreach ($GLOBALS as $name => $value) { if ($name === '_GET') { return $value; } } },
    'globals-argument' => fn () => array_intersect_key($GLOBALS, ['_GET' => 1]),
    'globals-copy' => function () { $all = $GLOBALS; return $all['_GET']; },
    'request' => fn () => $_REQUEST,
    'cookie' => fn () => $_COOKIE,
    'post' => fn () => $_POST,
    'files' => fn () => array_map(fn ($file) => [$file['name'], $file['size'], is_uploaded_file($file['tmp_name'])], $_FILES),
    'server' => fn () => [$_SERVER['REQUEST_METHOD'], $_SERVER['QUERY_STRING'], $_SERVER['HTTP_COOKIE'] ?? null],
    'filter' => fn () => filter_input(INPUT_GET, 'a', FILTER_VALIDATE_INT),
    'filter-has' => fn () => [filter_has_var(INPUT_GET, 'a'), filter_has_var(INPUT_COOKIE, 'c'), filter_has_var(INPUT_GET, 'z')],
    'filter-array' => fn () => filter_input_array(INPUT_GET),
    'filter-after-write' => function () { $_GET['a'] = 5; return filter_input(INPUT_GET, 'a'); },
    'assert' => function () { try { assert($_GET['a'] === 'x' || isset($GLOBALS['_GET']['z'])); } catch (AssertionError $e) { return $e->getMessage(); } },
    'assert-named' => function () { try { assert(assertion: $_GET['a'] === 'x'); } catch (AssertionError $e) { return $e->getMessage(); } },
    'task' => fn () => await(async(fn () => $_GET['a'])),
    'task-of-task' => fn () => await(async(function () { sleep(0.01); return await(async(fn () => $_GET['a'])); })),
    'after-wait' => function () { sleep(0.02); return $_GET['a']; },
    'fiber' => function () { $f = new Fiber(fn () => $_GET['a']); $f->start(); return $f->getReturn(); },
    'context' => fn () => Context::current()->withTimeout(1)->run(fn () => $_GET['a']),
    'phpinfo' => function () { ob_start(); phpinfo(INFO_VARIABLES); return str_contains((string) ob_get_clean(), "\$_GET['a']"); },
];

Cairo\Config::concurrency(getenv('CAIRO_CONCURRENCY'));
$http = new Cairo\Http\Server(getenv('CAIRO_HTTP'));
$way = fn (Cairo\Http\Request $r) => ['value' => $ways[$r->param('name')]()];
$http->get('/way/{name}', $way);
$http->post('/way/{name}', $way);

// Whether this request's superglobals were built, before its handler and
// after code that used none.
$http->get('/unused', function (Cairo\Http\Request $r, Context $ctx): array {
    $built = static fn (): bool => ((new ReflectionProperty(Cairo\Internal\Superglobals::class, 'filled'))->getValue()[0] ?? null) === $ctx->requestId;
    $before = $built();
    $a = $r->query('a') . ($GLOBALS['none'] ?? '');
    return [$a, $before, $built(), $_GET['a'], $built()];
});

// The visitor's session is found by its cookie.
$http->get('/session', function (): int {
    session_save_path(getenv('CAIRO_SESSIONS'));
    session_start();
    return $_SESSION['seen'] = ($_SESSION['seen'] ?? 0) + 1;
});

// A query with more than max_input_vars is PHP's warning, before any code of
// the app runs: an error handler that the app set does not get it.
$http->get('/unused-at-all', fn () => ['ok' => true]);
$http->get('/too-many', function (): array {
    set_error_handler(static fn (int $level, string $text) => throw new ErrorException($text));
    try {
        return ['count' => count($_GET)];
    } finally {
        restore_error_handler();
    }
});
$http->serve();
