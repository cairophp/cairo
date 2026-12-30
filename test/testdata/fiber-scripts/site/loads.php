<?php

// Class loaders of its own, one that waits, and what they load.

declare(strict_types=1);

$before = count(spl_autoload_functions());
spl_autoload_register(function (string $class): void {
    if (str_starts_with($class, 'Lib\\')) {
        usleep(1000);
        require __DIR__ . '/lib/' . (str_ends_with($class, 'Size') ? 'Thing' : substr($class, 4)) . '.php';
    }
});
$new = [class_exists('Lib\Thing', false), class_exists('Lib\Missing', false)];
new Lib\Thing('first');
usleep(random_int(500, 5000));
$made = unserialize(serialize(new Lib\Thing($_GET['n'], Lib\Size::Large)));
echo json_encode([$made, $new, count(spl_autoload_functions()) - $before, $made->size === Lib\Size::from('l')]), "\n";
