<?php

// For direct.php: where a native function's own PHP function could differ
// from Cairo\Native::call() and must not. How deep a value may be nested,
// though the function's parameter is a level of its own, and a result
// that is not of the type the function was registered with, which PHP
// would trust.

declare(strict_types=1);

/**
 * @return array<string, ?string>
 */
function native_direct_edges(): array
{
    return [...native_direct_depth(), ...native_direct_results()];
}

/**
 * A value is refused at the same depth whichever way it is passed.
 *
 * @return array<string, ?string>
 */
function native_direct_depth(): array
{
    $out = [];
    $taken = 0;
    for ($levels = 58; $levels <= 68; $levels++) {
        $deep = 1;
        for ($i = 0; $i < $levels; $i++) {
            $deep = [$deep];
        }
        $want = native_thrown('probe.wrap', ['value' => $deep]);
        $taken += str_starts_with($want, 'returned ') ? 1 : 0;
        $ways = ['by position' => fn () => \Native\Probe\wrap($deep), 'by name' => fn () => \Native\Probe\wrap(value: $deep),
            'waiting' => fn () => \Native\Probe\wrap_later($deep)];
        foreach ($ways as $way => $run) {
            $got = native_direct_thrown($run);
            $out["$levels levels, $way"] = $got === $want ? null : substr($got, 0, 120) . ' | Native::call(): ' . substr($want, 0, 120);
        }
    }
    $out['some depths are taken and some refused'] = $taken > 0 && $taken < 11 ? null : "$taken of 11 were taken";
    return $out;
}

/**
 * PHP and its compiler take a function's result for what the function
 * declares, so a result of another type never becomes one.
 *
 * @return array<string, ?string>
 */
function native_direct_results(): array
{
    $wrong = 'internal: cairo: the result is not of the type the function was registered with';
    $bytes = ['a float' => '04000000000000f83f', 'an integer' => '030100000000000000', 'null' => '00', 'a string' => '0505000000636169726f',
        'a list' => '06010000000301000000000000' . '00', 'a bool' => '02'];
    $want = [
        'raw_float' => ['a float' => 'returned 1.5'],
        'raw_list' => ['a list' => "returned array (\n  0 => 1,\n)", 'null' => 'returned NULL'],
    ];
    $out = [];
    foreach ($want as $function => $fits) {
        foreach (['', '_later'] as $how) {
            foreach ($bytes as $what => $hex) {
                $got = native_direct_thrown("Native\\Probe\\$function$how", $hex);
                $out["$function$how answers $what"] = $got === ($fits[$what] ?? $wrong) ? null : $got;
            }
            $got = native_direct_thrown("Native\\Probe\\$function$how", hex: $bytes[array_key_first($fits)]);
            $out["$function$how after them"] = $got === reset($fits) ? null : $got;
        }
    }
    return $out;
}
