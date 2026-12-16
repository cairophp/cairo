<?php

declare(strict_types=1);

/**
 * What a framework's container does when it builds from a closure: the
 * result of a method of its own is the last argument of the closure's call.
 */
final class Maker
{
    private int $made = 0;

    public function next(): int
    {
        return ++$this->made;
    }

    /** @param Closure(Maker, int): int $make */
    public function build(Closure $make): int
    {
        return $make($this, $this->next());
    }
}

/**
 * Builds with two closures in turn for $ms milliseconds: how often.
 *
 * PHP's JIT compiles next() by itself first, because C code calls it here.
 * So build() goes on after next() in compiled code of its own, which begins
 * at the opcode that stores next()'s result as the closure's argument and is
 * made for one of the two closures: for the other, PHP leaves it at its
 * first step and looks for an interrupt before that opcode has run, until
 * the JIT has compiled that way too (the first calls of any such code; with
 * opcache.jit_hot_side_exit=0, every call). No fiber gives way before that
 * opcode, and one that asked there for the next interrupt by itself was
 * interrupted at the same opcode for ever.
 */
function builds(int $ms): int
{
    $maker = new Maker();
    array_map([$maker, 'next'], range(1, 200));
    $makes = [
        static fn (Maker $maker, int $n): int => $n + 1,
        static fn (Maker $maker, int $n): int => $n + 2,
    ];
    $end = hrtime(true) + $ms * 1_000_000;
    // The clock is read every 1024 builds: PHP is interrupted after a call
    // of its own functions too, and would be there each time.
    for ($i = 0; ($i & 1023) !== 0 || hrtime(true) < $end; $i++) {
        $maker->build($makes[$i & 1]);
    }
    return $i;
}
