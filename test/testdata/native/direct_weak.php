<?php

// For direct.php: calls of a native function's own PHP function from a
// file whose types are not strict. PHP then converts an argument to its
// parameter's type as it does for any function, and refuses what has no
// such value.

/**
 * @return array<string, ?string>
 */
function native_direct_weak(): array
{
    $checks = [
        'numeric strings for integers' => fn () => \Native\Probe\sum('5', ' 6', 1) === 22,
        'a whole float for an integer' => fn () => \Native\Probe\sum(5.0, 6, false) === 11,
        'a string for a float' => fn () => \Native\Probe\scale('1.5', 2) === 3.0,
        'an integer for a string' => fn () => \Native\Probe\fail(5) === 'fine',
        'a float for a string, where the function waits' => fn () => \Native\Probe\typed_later(1, 2, 0, 1.5, null, null, null, null)['note'] === '1.5',
        'an object for a string' => fn () => \Native\Probe\typed(1, 2, 0, new NativeWords('worded'), null, null, null, null)['note'] === 'worded',
    ];
    $out = [];
    foreach ($checks as $what => $check) {
        try {
            $out["weak types: $what"] = $check() ? null : 'is not so';
        } catch (Throwable $e) {
            $out["weak types: $what"] = get_class($e) . ': ' . $e->getMessage();
        }
    }
    $refused = [
        'a word for an integer' => fn () => \Native\Probe\sum('five', 6, false),
        'an array for a float' => fn () => \Native\Probe\scale([], 2),
        'an array for a string' => fn () => \Native\Probe\fail([]),
    ];
    foreach ($refused as $what => $run) {
        try {
            $out["weak types: $what"] = 'was taken: ' . var_export($run(), true);
        } catch (TypeError $e) {
            $out["weak types: $what"] = null;
        }
    }
    return $out;
}

/** An object that PHP takes for a string. */
final class NativeWords
{
    public function __construct(private string $words)
    {
    }

    public function __toString(): string
    {
        return $this->words;
    }
}
