<?php

declare(strict_types=1);

// Run by test/own_test.go against the extension in own.c: every way out of
// each function gives what the code by hand gives, and nothing is left
// behind. Prints "ok" and the number of checks, or what differed.

$checks = 0;
$same = static function (string $what, mixed $got, mixed $want) use (&$checks): void {
    $checks++;
    if ($got !== $want) {
        echo "FAIL $what: got ", var_export($got, true), ', want ', var_export($want, true), "\n";
        exit(1);
    }
};

/** @param array<string, mixed> $options */
function own_t_connect(string $kind, string $host, float $timeout, array $options): mixed
{
    return match ($host) {
        'throws' => throw new RuntimeException('refused'),
        'null' => null,
        default => [$kind, $host, $timeout, count($options)],
    };
}

$group = ['verify_peer' => true, 'peer_name' => str_repeat('n', 40)];
foreach ([true, false] as $tls) {
    foreach (['example.org', 'null', 'throws'] as $host) {
        $results = [];
        foreach (['own_t_dial', 'own_t_dial_hand'] as $fn) {
            try {
                $results[] = $fn($tls, $host, 1.5, $group);
            } catch (RuntimeException $e) {
                $results[] = 'threw ' . $e->getMessage();
            }
        }
        $same("dial tls=" . var_export($tls, true) . " $host", $results[0], $results[1]);
    }
}
$same('the options are the caller\'s still', $group['peer_name'], str_repeat('n', 40));

$same('sum', own_t_sum(1000), own_t_sum_hand(1000));
$same('sum of none', own_t_sum(0), 0);
$same('pushed', own_t_push(1000), own_t_push_hand(1000));
$same('none pushed', own_t_push(0), 0);

// A literal of the script has no count: PHP's own add would have taken a
// reference that nobody gave (the peer_fingerprint fault).
$same('a literal', own_t_pin('peer_fingerprint', 'ab:cd'), ['peer_fingerprint' => 'ab:cd']);
$made = str_repeat('f', 64);
$same('a counted string', own_t_pin('peer_fingerprint', $made), ['peer_fingerprint' => $made]);
$same('and it is still the caller\'s', $made, str_repeat('f', 64));
$same('an array', own_t_pin('k', ['sha256' => $made]), ['k' => ['sha256' => $made]]);

$a = ['one' => str_repeat('1', 30)];
$b = new stdClass();
$verbs = own_t_verbs($a, $b);
$same('swapped', [$verbs['first'], $verbs['second']], [$b, $a]);
$same('a moved value leaves an empty place', $verbs['emptied'], true);
$same('a dropped value leaves an empty place', $verbs['dropped'], true);

$same('a shared array leaves a place with one count less', own_t_unshare($a, false), [1, true]);
$same('a shared object too', own_t_unshare($b, false), [1, true]);
$same('a value that has no count', own_t_unshare(7, false), [0, true]);
$same('a string that the process keeps', own_t_unshare('kept', false), [0, true]);
$same('an array that the process keeps', own_t_unshare([], false), [0, true]);
$same('and both are whole', [$a, get_object_vars($b)], [['one' => str_repeat('1', 30)], []]);

$same('a host', own_t_host('tcp://db.internal:5432'), 'db.internal');
$url = 'unix-socket-' . getmypid();
$same('a shared string', own_t_host($url), $url);

$same(
    'json',
    own_t_json(['verify_peer' => true]),
    'said twice, freed once: {"timeout":1.5,"tls":{"verify_peer":true},"host":"db.internal"}',
);

// Memory that knows its size, and what reaches past it. (The calls that do
// are a fatal error each, which test/own_test.go makes one at a time.)
$same('memory', own_t_memory(4, ''), '38 of 8');
// 7 + 9 + 2 + 3 + 4 in the counted memory, five links of 6 bytes of label each
// and the numbers 0 to 4, and of the list 12, 3, 6, 9: its first was taken.
$same('memory of libc', own_t_libc(5, ''), [25 + 100 * 40 + 10000 * 30, 5, 4, 4, 0]);
$same('no memory of libc', own_t_libc(0, ''), [0, 0, 0, 0, 0]);
// A full place frees what it had: the links 2, then 2 again, eight numbers and the last of them.
// Then the 7 of an element that was given away and came back, and 1: an
// owner with none gives none, and has none once it gave.
$same('moves to a full place, and an element given away comes back', own_t_moves(), [212187171, 'second', true, 'built', true]);
$same('an element with bytes behind it', own_t_tailed('a note', ''), '<a note>');
$same('an element with no bytes of its maker', own_t_tailed('', ''), '<>');
$same('an element that its owner frees', own_t_tailed('a note', 'kept'), true);
$same('a list', own_t_list(5, ''), [3004010, 1, 5, 0]);
$same('a list of the thread grows on', own_t_list(3, '')[2], 8);
$same('structs of the thread, a list in each', own_t_gates(3), [3, 3]);
$same('which grow on', own_t_gates(2), [5, 5]);
own_t_request_ended();
$same('and is forgotten with the request', own_t_list(3, '')[2], 3);
own_t_list_forget();
$same('and so are the structs', own_t_gates(1), [1, 1]);
own_t_gates_forget();
$same('a buffer', own_t_buffer('abcd', 1), 'a!cdabcd');
$same('a buffer written at its last byte', own_t_buffer('abcd', 15), 'abcdabcd');

$thing = new stdClass();
$same('an object', own_t_object($thing), $thing);
$same('an object that a function made', own_t_object_new(true) instanceof stdClass, true);
$same('and none in its place', own_t_object_new(false), true);
$same('a resource', own_t_resource(), [true, true, true]);
$same('an array', own_t_array(['a' => $made, 'b' => [$made]]), ['a' => $made, 'b' => [$made], 0 => 2]);
$same('an array that has no count', own_t_array([]), [0 => 0]);
$same('tables', own_t_tables($made), 106);
$same('a string that a function made', own_t_named(40), 'number 42');

final class Watches
{
    public function __destruct()
    {
        own_t_seen();
    }
}
own_t_drop_runs_code(new Watches());
$same('the slot is empty when the destructor runs', own_t_drop_kept(), 1);

$same('not known yet', own_t_known(), false);
$same('known for the request', own_t_known(), true);
$same('a known call', own_t_call_known(3), ['known', 'host', 3.0, 0]);
own_t_keep(42);
$same('values and a flag of the thread for the request', own_t_keep(), [42, 42, true]);
own_t_forget_flag();
$same('the flag alone forgotten ahead of the request\'s end', own_t_keep(), [42, 42, false]);
$same('text of the thread, and a piece of it', own_t_text('abcdef', 2, 3), [6, 'cde']);
$same('the text grows on', own_t_text('gh', 6, 2), [8, 'gh']);
$same('a piece of no length at its end', own_t_text('', 8, 0), [8, '']);
own_t_text_drop();
$same('dropped text is none', own_t_text('', 0, 0), [0, '']);
$same('bytes written over built text', own_t_overwrite('abcdef', 2, 'XY'), 'abXYef');
$same('up to its end', own_t_overwrite('abcdef', 4, 'XY'), 'abcdXY');
$same('and none at its end', own_t_overwrite('abcdef', 6, ''), 'abcdef');
$same('the arguments of a call that is only read', own_t_call_args('a', 2.5), [6, 5]);
$same('and is built again', own_t_text('ij', 1, 1), [2, 'j']);
own_t_request_ended();
$same('forgotten with the request', own_t_known(), false);
$same('and so are the values and the flag', own_t_keep(), [null, null, false]);
$same('and the text', own_t_text('', 0, 0), [0, '']);
own_t_text_drop();

$same('a value under a key of PHP\'s and under a name', own_t_under('host', $made), [1, true, true]);
$same('the text of a number is a number as a key, and itself as a name', own_t_under('7', $made), [2, true, true]);
$same('and the value is still the caller\'s', $made, str_repeat('f', 64));
$same('memory that a function made', own_t_made(41), 42);
$same('a function that made none', own_t_made(-1), null);
$same('memory of the process in a field', own_t_process_memory(), true);

$piece = str_repeat('p', 10);
$same(
    'text in a field, taken out',
    own_t_gather($piece, 3, true),
    ['before' => '', 'len' => 30, 'taken' => str_repeat('p', 30), 'left' => 0],
);
$same(
    'text in a field, none built',
    own_t_gather($piece, 0, true),
    ['before' => '', 'len' => 0, 'taken' => '', 'left' => 0],
);
$same(
    'text in a field, dropped and built in again',
    own_t_gather($piece, 3, false),
    ['before' => '', 'len' => 30, 'dropped' => 0, 'again' => 1],
);

$noneThrows = false;
function own_t_none(): mixed
{
    if ($GLOBALS['noneThrows']) {
        throw new RuntimeException('none');
    }
    return ['none', func_num_args(), str_repeat('r', 30)];
}
$same('a call with no argument', own_t_call_none(), ['none', 0, str_repeat('r', 30)]);
$noneThrows = true;
try {
    $threw = own_t_call_none();
} catch (RuntimeException $e) {
    $threw = 'threw ' . $e->getMessage();
}
$same('a call with no argument that throws', $threw, 'threw none');
$noneThrows = false;

// A value for PHP's input filter: the filter extension has its own copy,
// which filter_input() reads.
$seen = str_repeat('s', 30) . $piece;
own_t_filter('own_seen', $seen);
own_t_filter('own_empty', '');
if (function_exists('filter_input')) {
    $same('a value that the input filter took', filter_input(INPUT_GET, 'own_seen'), $seen);
    $same('an empty value that the input filter took', filter_input(INPUT_GET, 'own_empty'), '');
}

// Nothing is left behind: the same calls many times over leave the
// request's memory where it was, and libc's where libc tells.
$before = memory_get_usage();
$held = own_t_libc_held();
for ($i = 0; $i < 20000; $i++) {
    foreach (['example.org', 'null', 'throws'] as $host) {
        try {
            own_t_dial(($i & 1) === 0, $host, 1.5, $group);
        } catch (RuntimeException) {
        }
    }
    own_t_pin('peer_fingerprint', 'ab:cd');
    own_t_verbs($a, $b);
    own_t_host('tcp://db.internal:5432');
    own_t_json($group);
    own_t_sum(64);
    own_t_call_known($i);
    own_t_memory(16, '');
    own_t_libc(6, '');
    own_t_moves();
    own_t_tailed($piece, '');
    own_t_tailed($piece, 'kept');
    own_t_list(12, '');
    own_t_list_forget();
    own_t_gates(12);
    own_t_gates_forget();
    own_t_object_new(($i & 1) === 0);
    own_t_buffer('abcd', 0);
    own_t_object($b);
    own_t_resource();
    own_t_array($a);
    own_t_tables($made);
    own_t_named($i);
    own_t_gather($piece, 3, ($i & 1) === 0);
    own_t_call_none();
    own_t_filter('own_seen', $seen);
    own_t_under('host', $made);
    own_t_under('7', $seen);
    own_t_made($i);
    own_t_process_memory();
    own_t_text($piece, 5, 5);
    own_t_text_drop();
}
$same('memory after 20,000 rounds', memory_get_usage() - $before <= 4096, true);
$same("libc's memory after 20,000 rounds", $held < 0 || own_t_libc_held() - $held <= 65536, true);

echo "ok $checks\n";
