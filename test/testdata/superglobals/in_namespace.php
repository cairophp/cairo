<?php

declare(strict_types=1);

namespace Inside;

// The name of a function that this namespace has too.
function cairo_superglobal(): never
{
    throw new \LogicException('the wrong function');
}

function a(): string
{
    return $_GET['a'];
}
