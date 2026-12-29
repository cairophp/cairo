<?php

// For checks.php: what must hold of the way a quick native function is
// called. Native::call() is written in C for it, packs the arguments into
// a buffer that its thread keeps and takes the result in room on its
// stack, so the checks go around the sizes of both and through the PHP
// code that packing an object runs.

declare(strict_types=1);

use Cairo\Native;

/** An object whose packing runs $pack. */
final class NativePacked implements JsonSerializable
{
    public function __construct(private Closure $pack)
    {
    }

    public function jsonSerialize(): mixed
    {
        return ($this->pack)();
    }
}

enum NativeSuit: string
{
    case Hearts = 'hearts';
}

/**
 * @return array<string, ?string>
 */
function native_quick_way(): array
{
    return [...native_sizes(), ...native_packing(), ...native_alike(), ...native_signature()];
}

/**
 * Results around the room a result has on the stack (16,384 bytes, five of
 * which say that it is a string), arguments around what a thread keeps a
 * buffer for (64 KiB), and a failure longer than the room.
 *
 * @return array<string, ?string>
 */
function native_sizes(): array
{
    $out = [];
    foreach ([0, 1, 4097, 16_378, 16_379, 16_380, 16_385, 70_000, 2] as $i => $bytes) {
        $got = Native::call('probe.big', ['bytes' => $bytes]);
        $out["a result of $bytes bytes ($i)"] = $got === str_repeat('x', $bytes) ? null : 'came back with ' . strlen((string) $got) . ' bytes';
    }
    foreach ([65_000, 65_536, 70_000, 3, 300_000, 3] as $i => $bytes) {
        $value = ['s' => str_repeat(chr(65 + $i), $bytes), 'n' => $i];
        $out["arguments of $bytes bytes ($i)"] = native_sorted(Native::call('probe.echo', $value)) === native_sorted($value) ? null : 'came back changed';
    }
    $got = native_thrown('probe.fail', ['how' => 'long']);
    $out['a long failure'] = $got === 'error: ' . str_repeat('e', 20_000) ? null : substr($got, 0, 100);
    $out['a call after it'] = native_thrown('probe.fail', ['how' => 'fine']) === "returned 'fine'" ? null : 'failed';
    return $out;
}

/**
 * Packing an object runs its jsonSerialize(), which can call a native
 * function, throw, or suspend its fiber for another that calls one: each
 * call has its own arguments all the same.
 *
 * @return array<string, ?string>
 */
function native_packing(): array
{
    $out = [];
    $inner = new NativePacked(fn () => [
        'echo' => Native::call('probe.echo', ['deep' => str_repeat('y', 2000), 'more' => new NativePacked(fn () => Native::call('probe.big', ['bytes' => 9]))]),
        'typed' => Native::call('probe.typed', ['id' => 5, 'note' => str_repeat('n', 5000)])['note'],
    ]);
    $args = ['before' => str_repeat('a', 500), 'object' => $inner, 'after' => ['z', 1.5]];
    $want = ['before' => str_repeat('a', 500),
        'object' => ['echo' => ['deep' => str_repeat('y', 2000), 'more' => 'xxxxxxxxx'], 'typed' => str_repeat('n', 5000)],
        'after' => ['z', 1.5]];
    foreach (['probe.echo', 'probe.echo_later'] as $name) {
        $got = Native::call($name, $args);
        $out["calls while $name packs"] = native_sorted($got) === native_sorted($want) ? null : substr(var_export($got, true), 0, 300);
    }

    $got = native_thrown('probe.echo', ['a' => str_repeat('b', 100), 'o' => new NativePacked(fn () => throw new DomainException('while packing'))]);
    $out['an exception while packing'] = $got === 'DomainException: while packing' ? null : $got;
    $out['a call after it'] = Native::call('probe.echo', ['ok' => 1]) === ['ok' => 1] ? null : 'failed';

    $fiber = new Fiber(fn () => Native::call('probe.echo', [
        'a' => str_repeat('f', 1000), 'o' => new NativePacked(fn () => ['at' => Fiber::suspend('packing')]), 'z' => 'end',
    ]));
    $at = $fiber->start();
    $between = Native::call('probe.echo', ['b' => str_repeat('g', 3000)]);
    $fiber->resume('resumed');
    $got = $fiber->getReturn();
    $out['a fiber suspended while it packs'] = $at === 'packing' && $between === ['b' => str_repeat('g', 3000)]
        && $got === ['a' => str_repeat('f', 1000), 'o' => ['at' => 'resumed'], 'z' => 'end'] ? null : substr(var_export($got, true), 0, 300);
    return $out;
}

/**
 * Whatever PHP passes, the quick way and the way of a function that waits
 * answer alike: the same value, or the same exception.
 *
 * @return array<string, ?string>
 */
function native_alike(): array
{
    $referred = 'r';
    $self = ['k' => 1];
    $self['self'] = &$self;
    $deep = [];
    for ($i = 0; $i < 70; $i++) {
        $deep = [$deep];
    }
    $values = [
        'a reference' => ['x' => &$referred, 'l' => [1, 2]],
        'objects' => ['array' => new ArrayObject([1, 2]), 'std' => (object) ['a' => 1], 'empty' => new stdClass(),
            'date' => new DateTimeImmutable('2026-01-02T03:04:05Z'), 'enum' => NativeSuit::Hearts, 'closure' => fn () => 1],
        'integer keys' => [5 => 'a', 9 => 'b'],
        'mixed keys' => [0 => 'a', 'k' => 'b', 7 => ['7' => 'x']],
        'floats' => ['nan' => NAN, 'inf' => INF, 'minus zero' => -0.0, 'tiny' => PHP_FLOAT_MIN],
        'too deep' => $deep,
        'itself' => $self,
        'a resource' => ['r' => fopen('php://memory', 'r')],
        'an object that json refuses' => ['o' => new NativePacked(fn () => "\xff")],
    ];
    $out = [];
    foreach ($values as $name => $value) {
        foreach (['probe.echo', 'probe.typed'] as $function) {
            $quick = native_thrown($function, $value);
            $later = native_thrown($function . '_later', $value);
            $out["$function with $name"] = $quick === $later ? null : substr($quick, 0, 150) . ' | waiting: ' . substr($later, 0, 150);
        }
    }
    return $out;
}

/**
 * Native::call() is called as any static method is.
 *
 * @return array<string, ?string>
 */
function native_signature(): array
{
    $out = [];
    $one = ['x' => 1];
    $call = Native::call(...);
    $ways = [
        'named arguments' => fn () => Native::call(args: $one, name: 'probe.echo'),
        'a first-class callable' => fn () => $call('probe.echo', $one),
        'call_user_func' => fn () => call_user_func([Native::class, 'call'], 'probe.echo', $one),
        'a callable string' => fn () => call_user_func_array('Cairo\Native::call', ['args' => $one, 'name' => 'probe.echo']),
        'a name in another case' => fn () => \cairo\native::CALL('probe.echo', $one),
    ];
    foreach ($ways as $way => $run) {
        $out[$way] = $run() === $one ? null : 'came back changed';
    }
    $refused = [
        'a string for the array' => [fn () => Native::call('probe.echo', 'text'), TypeError::class],
        'an array for the name' => [fn () => Native::call([], []), TypeError::class],
        'no name' => [fn () => Native::call(), ArgumentCountError::class],
        'an argument more' => [fn () => Native::call('probe.echo', $one, 3), ArgumentCountError::class],
        'null for the name' => [fn () => Native::call(null), TypeError::class],
        'null for the name where types are not strict' => [fn () => call_user_func([Native::class, 'call'], null), TypeError::class],
        'null for the array' => [fn () => call_user_func([Native::class, 'call'], 'probe.echo', null), TypeError::class],
        'an unknown named argument' => [fn () => Native::call('probe.echo', nope: 1), Error::class],
    ];
    foreach ($refused as $what => [$run, $class]) {
        try {
            $run();
            $out[$what] = 'was taken';
        } catch (Throwable $e) {
            $out[$what] = $e instanceof $class ? null : get_class($e) . ': ' . $e->getMessage();
        }
    }
    $method = new ReflectionMethod(Native::class, 'call');
    $names = array_map(fn (ReflectionParameter $p) => $p->getName(), $method->getParameters());
    $out['its reflection'] = $method->isStatic() && $method->isPublic() && $names === ['name', 'args']
        && $method->getParameters()[1]->isOptional() && (string) $method->getReturnType() === 'mixed' ? null : implode(',', $names);
    return $out;
}
