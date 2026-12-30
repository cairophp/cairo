<?php

namespace Lib;

enum Size: string
{
    case Small = 's';
    case Large = 'l';

    public const Usual = self::Small;
}

final class Thing implements \JsonSerializable
{
    /** @var list<self> */
    public static array $all = [];

    public function __construct(public readonly string $n, public Size $size = Size::Usual)
    {
        self::$all[] = $this;
    }

    public function jsonSerialize(): array
    {
        return [$this->n, $this->size, count(self::$all)];
    }
}
