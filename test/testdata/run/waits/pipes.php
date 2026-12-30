<?php

declare(strict_types=1);

// Named pipes, whose open() waits for the other side, beside a task that
// ticks. Each case has a pipe of its own.

use Cairo\Context;
use Cairo\Sync\WaitGroup;

use function Cairo\sleep;

require __DIR__ . '/ticker.php';

$dir = sys_get_temp_dir() . '/cairo-pipes-' . bin2hex(random_bytes(6));
mkdir($dir, 0700);

function pipe(string $name): string
{
    global $dir;
    posix_mkfifo("$dir/$name", 0600);

    return "$dir/$name";
}

beside('read, the writer comes later', function (): string|false {
    $pipe = pipe('a');
    child("sleep 0.3; echo hi > $pipe");

    return file_get_contents($pipe);
});
beside('read, the writer waits already', function (): string|false {
    $pipe = pipe('b');
    child("echo hi > $pipe");
    sleep(0.2);

    return stream_get_contents(fopen($pipe, 'r'));
});
beside('the open is over before a byte came', function (): array {
    $pipe = pipe('c');
    child("exec 3> $pipe; sleep 0.5; echo late >&3");
    $start = hrtime(true);
    $stream = fopen($pipe, 'r');

    return [hrtime(true) - $start < 3e8, stream_get_contents($stream)];
});
beside('write, the reader comes later', function (): array {
    $pipe = pipe('d');
    child("sleep 0.3; cat $pipe", [1 => ['pipe', 'w']], $out);

    return [file_put_contents($pipe, 'hello'), stream_get_contents($out[1])];
});
beside('SplFileObject', function (): string {
    $pipe = pipe('e');
    child("sleep 0.3; echo line > $pipe");

    return (new SplFileObject($pipe, 'r'))->fgets();
});
beside('two tasks, a side each', function (): ?string {
    $pipe = pipe('f');
    $group = new WaitGroup();
    $read = null;
    $group->go(function () use ($pipe, &$read): void {
        $read = file_get_contents($pipe);
    });
    $group->go(function () use ($pipe): void {
        sleep(0.2);
        file_put_contents($pipe, 'from a task');
    });
    $group->wait();

    return $read;
});
foreach (['r', 'w'] as $mode) {
    beside("a timeout, $mode", fn () => Context::current()->withTimeout(0.2)->run(fn () => fopen(pipe("t$mode"), $mode)));
}
$on = false;

// What PHP does not wait for.
$both = fopen(pipe('g'), 'r+');
fwrite($both, 'z');
echo json_encode([fread($both, 1), @fopen("$dir/g", 'x'), @fopen("$dir/none", 'r')]), "\n";

array_map(unlink(...), glob("$dir/*"));
rmdir($dir);
