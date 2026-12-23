<?php

// For test/native_stubs_test.go: the functions of the namespace Native as
// reflection has them, in JSON. Run by the cairo binary it prints those
// the binary made, and by a plain PHP with stub files as its arguments
// those that the stubs declare: the two must agree.

declare(strict_types=1);

foreach (array_slice($argv, 1) as $stub) {
    require $stub;
}

$type = function (?ReflectionType $t): string {
    $parts = explode('|', ltrim((string) $t, '?'));
    if (str_starts_with((string) $t, '?')) {
        $parts[] = 'null';
    }
    sort($parts);
    return implode('|', $parts);
};
$out = [];
$defined = get_defined_functions();
foreach ([...$defined['internal'], ...$defined['user']] as $name) {
    if (!str_starts_with($name, 'native\\')) {
        continue;
    }
    $f = new ReflectionFunction($name);
    $params = array_map(function (ReflectionParameter $p) use ($type): string {
        $default = $p->isDefaultValueAvailable() ? ' = ' . json_encode($p->getDefaultValue()) : ($p->isOptional() ? ' optional' : '');
        return $type($p->getType()) . ' $' . $p->getName() . $default;
    }, $f->getParameters());
    $out[$f->getName()] = '(' . implode(', ', $params) . '): ' . $type($f->getReturnType());
}
ksort($out);
echo json_encode($out);
