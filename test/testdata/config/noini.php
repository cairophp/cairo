<?php

declare(strict_types=1);

$app = new Cairo\App();
$app->http()->get('/', fn () => Cairo\Http\Response::text(ini_get('memory_limit') . ' ' . var_export(php_ini_loaded_file(), true)));
return $app;
