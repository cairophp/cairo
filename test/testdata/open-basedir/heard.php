<?php

declare(strict_types=1);

/**
 * What PHP said while $call ran, and what it returned.
 *
 * @return array{result: mixed, heard: list<string>}
 */
function heard(Closure $call): array
{
    $heard = [];
    set_error_handler(static function (int $level, string $message) use (&$heard): bool {
        $heard[] = $message;
        return true;
    });
    try {
        return ['result' => $call(), 'heard' => $heard];
    } finally {
        restore_error_handler();
    }
}
