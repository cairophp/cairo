<?php

function counted(): int
{
    static $n = 0;
    return ++$n;
}
