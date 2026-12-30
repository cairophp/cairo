<?php

// Cairo\Config has every setting of the process that Cairo\App has, by the
// same name and with the same parameters, and declares the same with it.

declare(strict_types=1);

use Cairo\Config;
use Cairo\Hook;
use Cairo\Internal\Main;

$settings = [
    'threads' => [3],
    'offloadThreads' => [2],
    'concurrency' => ['isolated'],
    'maxInFlight' => [100],
    'maxRunning' => [2],
    'newestFirstAfter' => [0.2],
    'maxQueueWait' => [3.0],
    'maxRequests' => [1000],
    'maxMemory' => ['256M'],
    'maxTotalMemory' => ['2G'],
    'timeSlice' => [0.004],
    'sharedLimits' => [100, '2M', '32M'],
    'slowRequests' => [2.0],
    'heavyRoutes' => [0.5],
    'detectBlocking' => [0.5],
    'detectLeaks' => [true, ['Shop::$rows']],
    'detectRaces' => [false, ['Shop::$rows']],
    'tracing' => ['shop', 'http://127.0.0.1:4318', 0.5],
    'resetAfterRequest' => [static fn () => null],
    'hooks' => [Hook::ALL & ~Hook::PGSQL],
    'nonBlocking' => [['ctype'], true, 2],
    'blocking' => [['memcached']],
];

/** @return list<string> a method's parameters, as they are written */
function parameters(string $class, string $method): array
{
    return array_map(static function (\ReflectionParameter $p): string {
        $default = $p->isDefaultValueAvailable() ? ' = ' . json_encode($p->getDefaultValue()) : '';
        return $p->getType() . ($p->isVariadic() ? ' ...' : ' ') . $p->getName() . $default;
    }, (new \ReflectionMethod($class, $method))->getParameters());
}

$app = clone Main::$app;   // with nothing set yet
$names = [];
foreach ((new ReflectionClass(Config::class))->getMethods(ReflectionMethod::IS_PUBLIC) as $method) {
    if (in_array($method->getName(), ['configured', 'mode'], true)) {
        continue;   // they ask, and set nothing
    }
    $names[] = $method->getName();
    if (parameters(Config::class, $method->getName()) !== parameters($app::class, $method->getName())) {
        echo "the parameters of {$method->getName()}() are not App's\n";
    }
}
if (array_diff($names, array_keys($settings)) !== [] || array_diff(array_keys($settings), $names) !== []) {
    echo 'not in both: ', implode(' ', array_merge(array_diff($names, array_keys($settings)), array_diff(array_keys($settings), $names))), "\n";
}

foreach ($settings as $name => $args) {
    $before = clone Main::$app;
    Config::$name(...$args);
    $app->$name(...$args);
    if ($name !== 'detectRaces' && $before == Main::$app) {   // (it is off already)
        echo "$name() sets nothing\n";
    }
    if (Main::$app != $app) {   // every property, those that PHP keeps for itself too
        echo "$name() does not set what App's does\n";
    }
}
echo Main::$app->spec() == $app->spec() ? '' : "another declaration than App's\n", 'compared ', count($settings), "\n";
