<?php

// A Channel with a name in a script: what test/shared_channel_test.go wants
// printed, a line each.

declare(strict_types=1);

use Cairo\Channel;

use function Cairo\go;
use function Cairo\offload;
use function Cairo\select;

final class Job
{
    public function __construct(public string $what)
    {
    }
}

/** An offload thread has the channel that the script has, by its name. */
function fromAnotherThread(): int
{
    $jobs = Channel::named('jobs', 2);
    $jobs->send('from the offload thread');
    $jobs->send(new Job('an object'));
    return count($jobs);
}

function thrown(callable $try): string
{
    try {
        $try();
        return 'nothing';
    } catch (Throwable $e) {
        return $e::class;
    }
}

$jobs = Channel::named('jobs', 2);
echo 'new: ', json_encode([$jobs->capacity(), count($jobs), $jobs->isClosed()]), "\n";

$jobs->send(1);
$jobs->send(['a' => 1.5, 'b' => null, 'c' => "bytes \xff\x00"]);
$full = $jobs->trySend('one too many');
$first = $jobs->recv();
$second = $jobs->recv();
$empty = $jobs->tryRecv($nothing);
echo 'values: ', json_encode([$full, $first, $second === ['a' => 1.5, 'b' => null, 'c' => "bytes \xff\x00"], $empty, $nothing]), "\n";

$again = Channel::named('jobs', 2);
$again->send(null);
$again->send(false);
$jobs->tryRecv($null);
$jobs->tryRecv($false);
echo 'one channel by its name: ', json_encode([$again !== $jobs, $null, $false]), "\n";

echo 'another capacity: ', thrown(static fn () => Channel::named('jobs', 3)), ', ', thrown(static fn () => Channel::named('jobs')), "\n";

$left = offload('fromAnotherThread');
$text = $jobs->recv();
$job = $jobs->recv();
echo 'across threads: ', json_encode([$left, $text, $job instanceof Job, $job->what]), "\n";

// With no capacity a value goes from the sender's hands to the receiver's.
$hand = Channel::named('handover');
$got = new Channel(1);
// Before the task: once it waits, the value would be its.
$tried = $hand->trySend('nobody waits yet');
go(static function () use ($hand, $got): void {
    $got->send($hand->recv());
});
$hand->send('handed over');
echo 'no capacity: ', json_encode([$tried, $got->recv(), count($hand)]), "\n";

$jobs->send('left in it');
$jobs->close();
$jobs->close();
$drained = [];
foreach ($jobs as $value) {
    $drained[] = $value;
}
echo 'closed: ', json_encode([
    $jobs->isClosed(), $again->isClosed(), $drained, $jobs->tryRecv($none),
    thrown(static fn () => $jobs->send(1)), thrown(static fn () => $jobs->trySend(1)), thrown(static fn () => $jobs->recv()),
]), "\n";

echo 'refused: ', json_encode([
    'select' => thrown(static fn () => select([$hand])),
    'select to send' => thrown(static fn () => select([[$hand, 1]])),
    'a closure' => thrown(static fn () => $hand->trySend(static fn () => 1)),
    'no name' => thrown(static fn () => Channel::named('')),
    'too many places' => thrown(static fn () => Channel::named('large', 65537)),
    'the most places' => thrown(static fn () => Channel::named('largest', 65536)),
    'negative' => thrown(static fn () => Channel::named('negative', -1)),
    'a value past the limit' => thrown(static fn () => Channel::named('largest', 65536)->send(str_repeat('x', 1 << 20))),
    'cloned' => thrown(static fn () => clone $hand),
]), "\n";

$room = Channel::named('room', 100);
$full = thrown(static function () use ($room): void {
    for ($i = 0; $i < 70; $i++) {
        $room->send(str_repeat('x', 1000000));
    }
});
$held = count($room);
while ($room->tryRecv()) {
}
echo 'memory: ', json_encode([$full, $held, thrown(static fn () => $room->send(str_repeat('x', 1000000)))]), "\n";
