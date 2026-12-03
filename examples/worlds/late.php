<?php

declare(strict_types=1);

/** Loaded by a request: its statics are declared with constant expressions. */
final class Late
{
    public const ADMIN = 'root';
    public const MAX = 10;

    /** @var array<string, string> */
    public static array $roles = [self::ADMIN => 'admin'];
    public static int $limit = self::MAX * 2;
    public static ?string $owner = null;
}
