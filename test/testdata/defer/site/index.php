<?php

// A script of a folder that uses nothing of Cairo but defer(): the runtime
// loads for the one that is outside every function (test/defer_test.go).

use function Cairo\defer;

function page(): string
{
    defer(function (): void { echo 'deferred, '; });
    echo 'body, ';
    return 'returned';
}

echo page();
if (isset($_GET['script'])) {
    defer(error_log(...), 'the script is over');
}
if (isset($_GET['spin'])) {
    (function (): void {
        defer(error_log(...), 'the script was stopped');
        while (true) {
            try {
                for ($i = 0;; $i++);
            } catch (Throwable) {
            }
        }
    })();
}
