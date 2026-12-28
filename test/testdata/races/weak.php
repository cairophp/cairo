<?php

// No strict types here: PHP converts what it assigns to a typed property.

function put(string $property, mixed $value): void
{
    S::$$property = $value;
}

function weakly(Closure $assign): string
{
    try {
        $assign();
        return 'set';
    } catch (TypeError) {
        return 'refused';
    }
}
