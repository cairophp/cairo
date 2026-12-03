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

        /**
         * One booted app for all the requests of a thread. From now on each
         * world has its own values for the declared properties of $objects
         * too, and starts with what they hold now, as it starts with what
         * the statics held when the first World was made. A thread boots
         * its app once, outside every world, keeps the app's objects, and
         * runs each request in a world on that one app:
         *
         *     $app = bootTheApp();                 // once, outside every world
         *     World::keep($theObjectsOfTheApp);
         *
         *     $response = $world->run(fn () => $app->handle($request));   // each request
         *
         * Hand it every object that the app leads to, through properties,
         * arrays and statics: one that is left out is one object for all
         * requests, with what the last of them set. So is what is no
         * declared property: a dynamic property, what PHP's own collections
         * hold (ArrayObject, SplObjectStorage, a WeakMap), a static variable
         * of a function, a global. What must be the thread's (a pool, a
         * cache) belongs there, or in an object that is not kept. Objects of
         * PHP's own classes, enum cases and lazy objects are left as they
         * are, and an object that is kept already is not kept again. A kept
         * object lives as long as its thread.
         *
         * Call it outside every world: inside one it throws an Error.
         * Returns how many values a world has now, the static properties
         * and these: what moves when the thread goes on with another world.
         *
         * @param array<array-key, object> $objects
         */
        public static function keep(array $objects): int
        {
            return \cairo_world_keep(__DIR__, $objects);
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
