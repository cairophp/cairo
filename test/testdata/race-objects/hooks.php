<?php

// What PHP has from 8.4 on, for server.php.

declare(strict_types=1);

use Cairo\Http\Request;

final class Hooked
{
    public ?string $user = null {
        get => $this->user . '!';
        set(?string $user) => strtolower((string) $user);
    }
    public string $virtual {
        get => 'v' . $this->user;
    }
}

final class Lazy
{
    public ?string $user = null;
    public int $made = 0;
}

$hooked = new Hooked();
$ghost = (new ReflectionClass(Lazy::class))->newLazyGhost(static function (Lazy $l): void {
    $l->made++;
});
$proxy = (new ReflectionClass(Lazy::class))->newLazyProxy(static fn (): Lazy => new Lazy());

// Read and changed through the hooks and not beside them: no crash, and each
// use has PHP's answer.
$route('/hooks', static function (Request $r) use ($hooked, $ghost, $proxy): string {
    $hooked->user = strtoupper($r->query('u'));
    $ghost->made += 0;
    $proxy->made += 1;
    return $hooked->user . $hooked->virtual . $ghost->made . (int) ($proxy->made > 0);
});
