<?php

// The hooks of a property defer as any function does (PHP 8.4 and newer): one
// with a body, and one that is an expression (test/defer_test.go).

declare(strict_types=1);

use function Cairo\defer;

final class Door
{
    private int $opened = 0;

    public string $state = 'closed' {
        get {
            defer(printf(...), ' read');
            print 'reads';
            return $this->state;
        }
        set (string $value) {
            defer(printf(...), " was $this->state\n");
            $this->state = $value;
            print "now $value";
        }
    }

    public int $count {
        get => [defer(printf(...), ', counted'), ++$this->opened][1];
    }
}

$door = new Door();
$door->state = 'open';
echo ', ', $door->state, "\n";
echo $door->count, "\n";
