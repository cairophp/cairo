<?php

declare(strict_types=1);

// What an app registers for the end of a command: a report of a fatal error,
// which allocates as a framework's does, and then reads the script's globals.
register_shutdown_function(static function (): void {
    $report = [];
    for ($i = 0; $i < 2000; $i++) {
        $report[] = str_repeat('-', 64) . $i;
    }
    echo json_encode([
        'list' => $GLOBALS['list'] ?? null,
        'text' => $GLOBALS['text'] ?? null,
        'inner' => $GLOBALS['inner'] ?? null,
        'never' => array_key_exists('never', $GLOBALS),
        'lines' => count($report),
    ]), "\n";
});
