<?php

// Cairo\World: a booted app's own values for static properties.
// Loaded by runtime.php's autoloader on first use.

declare(strict_types=1);

namespace Cairo {

    /**
     * Its own values for the static properties of the app's classes, for
     * code that was written for one app per process. A framework's booted
     * app keeps state in statics: its container, its facades, what its
     * packages remember. A thread that runs several booted apps side by
     * side, one for each request in flight, gives each app a world, and
     * runs each request in the world of its app:
     *
     *     $world = new World();
     *     $app = $world->run(fn () => bootTheApp());          // once
     *
     *     $response = $world->run(fn () => $app->handle($request));   // each request
     *
     * Inside run() every static property of every class of the app and its
     * packages holds this world's value, with no list of them: a class that
     * is loaded later is included. A world starts with each static as its
     * class declares it (as it was when the first World was made, for a
     * class that was loaded by then), and keeps what its code sets from one
     * run() to the next, as a worker process keeps it between requests. The
     * async() tasks that the code starts run in its world too.
     *
     * Outside every world the statics hold the thread's own values: what
     * they held when the first World was made, and what code outside every
     * world has set since. Cairo's own classes and the statics of
     * RequestLocal::register() are not part of a world; register those
     * before the first World is made. A static variable of a function
     * (static $x in its body) is not a static property: every world shares
     * it. Needs PHP 8.2.
     */
    final class World
    {
        private readonly int $id;

        public function __construct()
        {
            $this->id = \cairo_world_new(__DIR__);
        }

        public function __destruct()
        {
            \cairo_world_free($this->id);
        }

        /**
         * Run $fn in this world and return what it returns. The code that
         * called run() is back in its own world afterwards.
         *
         * @template T
         * @param callable(): T $fn
         * @return T
         */
        public function run(callable $fn): mixed
        {
            $outer = \cairo_world_enter($this->id);
            try {
                return $fn();
            } finally {
                \cairo_world_enter($outer);
            }
        }

        private function __clone()
        {
        }

        /** @return never */
        public function __serialize(): array
        {
            throw new \LogicException('a Cairo\World belongs to its thread: it cannot be serialized');
        }
    }
}
