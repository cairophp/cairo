<?php

use Cairo\Http\Response;

function inAFunction() { return fn () => Response::text('function'); } $GLOBALS['routes'] = ['/top' => fn () => Response::text('top')];

$word = 'used';
$GLOBALS['routes']['/used'] = function () use ($word) {
    static $calls = 0;
    return Response::text($word . ++$calls);
};

if (!function_exists('inACondition')) {
    function inACondition(): Closure
    {
        return fn () => Response::text('condition');
    }
}

(function (): void {
    function innerOne(): Closure
    {
        return fn () => Response::text('inner');
    }
})();

error_log('mode: ' . Cairo\Config::mode());   // on the program's thread, and on each one that copies it
