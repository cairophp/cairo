<?php

// What a request finds of its thread: each thing is one that the thread
// settles once, as it starts.

declare(strict_types=1);

return static function (): array {
    // Whose what putenv() sets is.
    $left = getenv('CAIRO_TEST_LEFT');
    putenv('CAIRO_TEST_LEFT=an earlier request');
    // Whose output buffer a task writes into.
    ob_start();
    Cairo\await(Cairo\async(static function (): void {
        echo 'written';
    }));
    $buffer = ob_get_clean();
    // Whether a function on the non-blocking list suspends only its fiber:
    // the code that started the task goes on before the task has ended.
    $ended = false;
    $task = Cairo\async(static function () use (&$ended): void {
        shell_exec('sleep 0.1');
        $ended = true;
    });
    $suspends = !$ended;
    Cairo\await($task);
    // How many functions a job adds to the list of its offload thread.
    $listed = Cairo\offload('cairo_nonblocking', ['standard:shell_exec' => 5]);
    try {
        $session = session_start(['use_cookies' => 0, 'cache_limiter' => '']);
        session_destroy();
    } catch (Error $e) {
        $session = $e->getMessage();
    }
    return [
        'left' => $left,
        'buffer' => $buffer,
        'suspends' => $suspends,
        'listed' => $listed,
        'session' => $session,
        'opcache' => array_map(ini_get(...), ['opcache.enable', 'opcache.validate_timestamps', 'opcache.revalidate_freq']),
    ];
};
