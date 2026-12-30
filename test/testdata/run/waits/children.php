<?php

declare(strict_types=1);

// Every way to wait for the end of a child, beside a task that ticks.

use Cairo\Context;
use Cairo\Sync\WaitGroup;

require __DIR__ . '/ticker.php';

beside('waitpid', function (): array {
    $pid = child(later() . 'exit 3');

    return [pcntl_waitpid($pid, $status) === $pid, pcntl_wexitstatus($status)];
});
beside('waitpid with its usage', function (): array {
    $pid = child(later() . 'exit 4');

    return [pcntl_waitpid($pid, $status, 0, $usage) === $pid, pcntl_wexitstatus($status), isset($usage['ru_utime.tv_sec'])];
});
beside('wait', function (): array {
    $pid = child(later() . 'exit 5');

    return [pcntl_wait($status) === $pid, pcntl_wexitstatus($status)];
});
beside('a child that stops and goes on', function (): array {
    $pid = child(later() . 'kill -STOP $$; exit 6');
    pcntl_waitpid($pid, $stopped, WUNTRACED);
    posix_kill($pid, SIGCONT);
    pcntl_waitpid($pid, $ended);

    return [pcntl_wifstopped($stopped), pcntl_wexitstatus($ended)];
});
beside('a timeout leaves the child', function (): array {
    $pid = child(later(30) . 'exit 7');
    try {
        Context::current()->withTimeout(0.1)->run(fn () => pcntl_waitpid($pid, $status));
        $first = 'none';
    } catch (Context\DeadlineExceeded) {
        $first = 'timeout';
    }

    return [$first, pcntl_waitpid($pid, $status) === $pid, pcntl_wexitstatus($status)];
});
beside('ten tasks', function (): int {
    $group = new WaitGroup();
    $ended = 0;
    for ($i = 0; $i < 10; $i++) {
        $group->go(function () use (&$ended): void {
            child(later() . 'exit 0');
            $ended += pcntl_wait($status) > 0 ? 1 : 0;
        });
    }
    $group->wait();

    return $ended;
});
$on = false;

// What has nothing to wait for answers at once, as PHP does.
$pid = child('read end', [0 => ['pipe', 'r']], $input);
$first = pcntl_waitpid($pid, $status, WNOHANG);
fclose($input[0]);
echo json_encode([$first, pcntl_waitpid($pid, $status) === $pid]), "\n";
echo json_encode([pcntl_wait($status), pcntl_get_last_error() === PCNTL_ECHILD]), "\n";

if (function_exists('pcntl_waitid')) { // PHP 8.4
    $pid = child('read end; exit 8', [0 => ['pipe', 'r']], $input);
    fclose($input[0]);
    echo json_encode([pcntl_waitid(P_PID, $pid, $info, flags: WEXITED), $info['status']]), "\n";
}
