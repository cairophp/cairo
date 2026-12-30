<?php

// Code and values that a script has to give back as it ends.

if (true) {
    enum Suit: string
    {
        case Hearts = 'h';
        case Spades = 's';
    }

    interface Shape
    {
    }

    trait Named
    {
        public static array $names = [];
    }

    class Square implements Shape
    {
        use Named;

        public $self;
        public $f;

        public function __construct()
        {
            $this->self = $this;
            $this->f = fn () => $this;
            self::$names[] = str_repeat('n', 5000);
        }
    }
}
for ($i = 0; $i < 20; $i++) {
    $all[] = [new Square(), new class () extends Square {
    }, Suit::from('h'), fn () => $i];
}
array_map(fn ($each) => $each[3](), $all);
set_error_handler(fn () => true);
spl_autoload_register(fn () => null);
define('GROWS', [str_repeat('c', 5000)]);
eval('function grown() { static $x = []; $x[] = str_repeat("s", 5000); return count($x); }');
usleep(200);
echo grown(), count(Square::$names), "\n";
