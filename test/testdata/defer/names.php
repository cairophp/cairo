<?php

// Whose defer() a call is, by the rules of PHP's names: Cairo's, or another
// library's of the same name (test/defer_test.go). Three namespaces, each
// with its own imports.

namespace Other\Queue {
    function defer(callable $fn, mixed ...$args): void
    {
        echo ' other';
    }

    class Bag
    {
        public function run(): void
        {
            defer(fn () => print(' never'));   // this namespace's
            namespace\defer(fn () => print(' never'));
            \Cairo\defer(fn () => print(' cairo'));
        }
    }
}

namespace Uses\Other {
    use Other\Queue as Cairo;                      // Cairo is another namespace here

    use function Other\Queue\defer;

    function run(): void
    {
        defer(fn () => print(' never'));
        Cairo\defer(fn () => print(' never'));
        \Cairo\defer(fn () => print(' cairo'));
    }
}

namespace Uses\Both {
    use Cairo as Runtime;
    use Other\{Queue, Queue\Bag};

    use function Cairo\defer as atEnd;
    use function Other\Queue\{defer as queued};

    function run(): void
    {
        queued(fn () => print(' never'));
        Queue\defer(fn () => print(' never'));
        atEnd(fn () => print(' cairo'));
        Runtime\defer(fn () => print(' cairo'));
        new Bag();
    }
}

namespace Cairo {
    // A package may add to this namespace: its defer() is Cairo's.
    function runInCairo(): void
    {
        defer(fn () => print(' cairo'));
        namespace\defer(fn () => print(' cairo'));
    }
}

namespace {
    use function Cairo\defer;

    function run(): void
    {
        defer(fn () => print(' cairo'));
    }

    foreach (['Other\Queue' => [new Other\Queue\Bag(), 'run'], 'Uses\Other' => 'Uses\Other\run', 'Uses\Both' => 'Uses\Both\run', 'Cairo' => 'Cairo\runInCairo', 'none' => 'run'] as $name => $run) {
        echo $name, ':';
        $run();
        echo "\n";
    }
}
