<?php

// What code gets of the function that runs a classic request's script when
// it calls the function itself: whether the file outside the setting ran,
// what it said, what PHP said of it, and where the code is afterwards.

declare(strict_types=1);

$heard = [];
set_error_handler(static function (int $level, string $message) use (&$heard): bool {
    if ((error_reporting() & $level) !== 0) {   // not where the code asked for silence (@)
        $heard[] = $message;
    }
    return true;
});
$before = getcwd();
ob_start();
$ran = \cairo_run_script((string) getenv('CAIRO_TEST_OUTSIDE'));
$said = ob_get_clean();
restore_error_handler();
http_response_code(200);   // PHP made it 500 where it could not open the file
echo json_encode(['ran' => $ran, 'said' => $said, 'heard' => $heard, 'before' => $before, 'after' => getcwd()]);
