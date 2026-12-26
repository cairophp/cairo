<?php
/**
 * Lists where PHP files name a function that guides for a hardened php.ini
 * put in disable_functions: a call, an import (`use function`) and a string
 * that may be a callable. One line each:
 *
 *   php/uploaded_file.php:49: move_uploaded_file
 *
 * PHP takes a listed function away before any PHP code runs, Cairo's own
 * included: where php.ini lists it, a line of the runtime that calls it ends
 * with "Call to undefined function". What the runtime needs of such a
 * function is a function in C with that one meaning (cairo_log(),
 * cairo_see_new_code()), which gives an app nothing that the list took from
 * it. test/disabled_calls_test.go runs this over the runtime's PHP files.
 * Needs ext-tokenizer.
 *
 *   php scripts/disabled-calls.php [file...]
 */

declare(strict_types=1);

// The names that such guides and the presets of hosting panels list (OWASP's
// PHP Configuration Cheat Sheet is one of the guides).
const DISABLED = [
    'apache_setenv', 'chdir', 'chgrp', 'chmod', 'chown', 'chroot', 'curl_exec', 'curl_multi_exec',
    'dbase_open', 'dl', 'error_log', 'exec', 'highlight_file', 'imap_open', 'ini_alter',
    'ini_restore', 'ini_set', 'link', 'mkdir', 'move_uploaded_file', 'openlog', 'parse_ini_file',
    'passthru', 'pcntl_alarm', 'pcntl_exec', 'pcntl_fork', 'pcntl_get_last_error',
    'pcntl_getpriority', 'pcntl_setpriority', 'pcntl_signal', 'pcntl_signal_dispatch',
    'pcntl_sigprocmask', 'pcntl_sigtimedwait', 'pcntl_sigwaitinfo', 'pcntl_strerror', 'pcntl_wait',
    'pcntl_waitpid', 'pcntl_wexitstatus', 'pcntl_wifcontinued', 'pcntl_wifexited',
    'pcntl_wifsignaled', 'pcntl_wifstopped', 'pcntl_wstopsig', 'pcntl_wtermsig', 'phpinfo', 'popen',
    'posix_mkfifo', 'proc_close', 'proc_get_status', 'proc_nice', 'proc_open', 'proc_terminate',
    'putenv', 'readlink', 'rename', 'rmdir', 'shell_exec', 'show_source', 'symlink', 'syslog',
    'system',
];

// After one of these a name before a bracket is a method's, a declaration's
// or a class's.
const NOT_A_CALL = [T_OBJECT_OPERATOR, T_NULLSAFE_OBJECT_OPERATOR, T_DOUBLE_COLON, T_FUNCTION, T_NEW];

/**
 * The function that the token at $i names, or '' where it names none: a name
 * before a bracket (`chmod(...)` too), the name of a `use function`, and a
 * string, unless it is a key.
 *
 * @param list<PhpToken> $t
 */
function named(array $t, int $i): string
{
    $before = $t[$i - 1] ?? null;
    $after = $t[$i + 1] ?? null;
    if ($t[$i]->is(T_CONSTANT_ENCAPSED_STRING)) {
        $key = $after?->is(T_DOUBLE_ARROW) || ($before?->is('[') && $after?->is(']'));
        return $key ? '' : stripslashes(substr($t[$i]->text, 1, -1));
    }
    if (!$t[$i]->is([T_STRING, T_NAME_FULLY_QUALIFIED])) {
        return '';
    }
    $imported = $before?->is(T_FUNCTION) && ($t[$i - 2] ?? null)?->is(T_USE);
    $called = $after?->is('(') && !$before?->is(NOT_A_CALL);
    return $imported || $called ? $t[$i]->text : '';
}

/** @return list<string> a line for each such name in $file, which the lines call $name */
function disabled(string $file, string $name): array
{
    $t = array_values(array_filter(
        PhpToken::tokenize((string) file_get_contents($file)),
        static fn (PhpToken $token): bool => !$token->isIgnorable(),
    ));
    $lines = [];
    foreach ($t as $i => $token) {
        $function = strtolower(ltrim(named($t, $i), '\\'));
        if (in_array($function, DISABLED, true)) {
            $lines[] = "$name:{$token->line}: $function\n";
        }
    }
    return $lines;
}

$root = dirname(__DIR__);
$files = array_slice($argv, 1) ?: [...(glob("$root/internal/core/php/*.php") ?: []), ...(glob("$root/php/*.php") ?: [])];
foreach ($files as $file) {
    echo implode('', disabled($file, str_starts_with($file, "$root/") ? substr($file, strlen($root) + 1) : $file));
}
