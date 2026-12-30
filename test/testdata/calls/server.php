<?php

// PHP's own functions that call the app's code, which waits in each of them
// while other requests do the same.

declare(strict_types=1);

use Cairo\Http\Request;
use Cairo\Http\Response;
use Cairo\Http\Server;

use function Cairo\sleep;

function pause(int $most = 4): void
{
    sleep(mt_rand(0, $most) / 1000);
}

/** Holds PHP's own way to sleep, which a call that no fiber may leave makes with its thread. */
function hold(): void
{
    usleep(mt_rand(0, 1000));
}

final class Part
{
    public ?self $self;

    public function __construct(public string $name)
    {
        $this->self = $this;
    }

    /** @return list<string> */
    public function __sleep(): array
    {
        pause();
        return ['name', 'self'];
    }

    public function __wakeup(): void
    {
        pause();
    }
}

final class Whole
{
    /** @param list<Part> $parts */
    public function __construct(public string $name, public array $parts)
    {
    }

    /** @return array<string, mixed> */
    public function __serialize(): array
    {
        pause();
        return ['name' => $this->name, 'parts' => $this->parts];
    }

    /** @param array<string, mixed> $data */
    public function __unserialize(array $data): void
    {
        pause();
        ['name' => $this->name, 'parts' => $this->parts] = $data;
    }
}

final class Named implements Stringable
{
    public function __construct(private string $name)
    {
    }

    public function __toString(): string
    {
        hold();
        return $this->name;
    }
}

final class Closing
{
    /** @var list<string> */
    public static array $did = [];

    public function __destruct()
    {
        usleep(2000);
        [$here, $there] = stream_socket_pair(STREAM_PF_UNIX, STREAM_SOCK_STREAM, 0);
        fwrite($there, "bye\n");
        self::$did[] = trim((string) fgets($here));
    }
}

spl_autoload_register(static function (string $class): void {
    if (str_starts_with($class, 'Made')) {
        pause(20);
        eval("final class $class { public const NAME = '$class'; }");
    }
});

$http = new Server((string) getenv('CAIRO_HTTP'));
$http->get('/serialize/{who}', function (Request $r): string {
    $who = $r->param('who');
    $whole = new Whole($who, [new Part("$who-1"), new Part("$who-2")]);
    $back = unserialize(serialize([$whole, $whole, new Part($who)]));
    $names = array_map(static fn (Part $p): string => $p->self === $p ? $p->name : 'another object', [...$back[0]->parts, $back[2]]);
    return $back[0] === $back[1] ? implode(' ', $names) : 'two objects';
});
$http->get('/usort/{who}', function (Request $r): string {
    $who = $r->param('who');
    $list = ["$who-3", "$who-1", "$who-4", "$who-2"];
    usort($list, static function (string $a, string $b) use ($who): int {
        pause();
        return $a[0] === $who && $b[0] === $who ? $a <=> $b : throw new LogicException("$who was asked about $a and $b");
    });
    return implode(' ', $list);
});
$http->get('/multisort/{who}', function (Request $r): string {
    $who = $r->param('who');
    $names = [new Named("$who-3"), new Named("$who-1"), new Named("$who-2")];
    $numbers = [3, 1, 2];
    array_multisort($names, SORT_STRING, $numbers);
    return implode(' ', $names) . ' ' . implode($numbers);
});
$http->get('/replace/{who}', function (Request $r): string {
    $who = $r->param('who');
    $long = preg_replace_callback('/' . str_repeat('(\w)', 33) . '/', static function (array $m): string {
        hold();
        return $m[1] . $m[33];
    }, str_repeat($who, 33));
    return $long . ' ' . preg_replace_callback('/(\w)(\d)/', static function (array $m): string {
        pause();
        return $m[2] . $m[1];
    }, "{$who}1 {$who}2 {$who}3");
});
$http->get('/autoload/{class}', function (Request $r): string {
    $class = 'Made' . $r->param('class');
    return $class::NAME;
});
$http->get('/destructor', function (): Response {
    $closing = new Closing();
    unset($closing);
    return Response::json(array_splice(Closing::$did, 0));
});
$http->serve();
