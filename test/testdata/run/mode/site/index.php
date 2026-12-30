<?php

declare(strict_types=1);

function declared_in_each_request(): string
{
    return PHP_SAPI;
}

echo declared_in_each_request(), ' ', $_GET['q'] ?? '-';
