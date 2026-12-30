<?php

declare(strict_types=1);

// The name that PHP has for how it runs, in a file that both the program and
// its handlers call: compiled code keeps where it found the constant.
function name(): string
{
    return PHP_SAPI . ' ' . php_sapi_name();
}
