<?php
/**
 * Values that go from a program's thread to the threads that answer its
 * requests (main_code.php): packed as data that names each object by a
 * number, so that two values which led to one object lead to one object
 * there too, and objects that lead to each other are no trouble.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    /**
     * @internal On a class of Cairo's own: a program's threads get copies of
     * its objects as of the app's. One without it belongs to its thread.
     */
    #[\Attribute(\Attribute::TARGET_CLASS)]
    final class Copied
    {
        /** @param list<string> $except properties that start on each thread as the class declares them */
        public function __construct(public readonly array $except = [])
        {
        }
    }

    /** @internal a value that the threads cannot have a copy of, and what to do instead */
    final class NotCopied extends \LogicException
    {
        /** Its place is the program's call that needed the copy: serve(), or a wait of the file. */
        public function __construct(string $message)
        {
            parent::__construct($message);
            foreach ($this->getTrace() as $frame) {
                if (isset($frame['file']) && MainCode::ofProgram($frame['file'])) {
                    [$this->file, $this->line] = [$frame['file'], $frame['line']];
                    return;
                }
            }
        }
    }

    /** @internal the packing side */
    final class MainValues
    {
        /** @var \SplObjectStorage<object, int> */
        private \SplObjectStorage $numbers;
        /** @var list<object> by their numbers */
        private array $order = [];
        /** @var array<int, list<mixed>> what each object is made of */
        private array $objects = [];
        /** @var array<string, true> the program's files that a packed closure stands in */
        public array $files = [];

        public function __construct()
        {
            $this->numbers = new \SplObjectStorage();
        }

        /** @return array<int, list<mixed>> */
        public function objects(): array
        {
            return $this->objects;
        }

        /** $value as data: null and a scalar as they are, an array as ['a', its elements], an object as ['o', its number]. */
        public function put(mixed $value, string $at): mixed
        {
            if ($value === null || \is_scalar($value)) {
                return $value;
            }
            if (\is_array($value)) {
                $packed = [];
                foreach ($value as $key => $element) {
                    $packed[$key] = $this->put($element, $at);
                }
                return ['a', $packed];
            }
            if (!\is_object($value)) {
                throw new NotCopied("$at: an open file or socket belongs to the program's thread. Open it in the handler, or have one task own it and send to it on a Channel::named()");
            }
            if (!isset($this->numbers[$value])) {
                $number = \count($this->order);
                $this->numbers[$value] = $number;
                $this->order[] = $value;
                $this->objects[$number] = [];   // its place: what it is made of can lead back to it
                $this->objects[$number] = $this->describe($value, $at);
            }
            return ['o', $this->numbers[$value]];
        }

        /**
         * put(), for a value that the threads can do without: false, with
         * nothing left of it here, when they cannot have it.
         */
        public function may(mixed $value, string $at, mixed &$packed): bool
        {
            $before = \count($this->order);
            try {
                $packed = $this->put($value, $at);
                return true;
            } catch (NotCopied) {
                while (\count($this->order) > $before) {
                    $object = array_pop($this->order);
                    unset($this->numbers[$object], $this->objects[\count($this->order)]);
                }
                return false;
            }
        }

        /** @return list<mixed> */
        private function describe(object $value, string $at): array
        {
            if (isset(Main::$named[$value])) {
                return ['named', ...Main::$named[$value]];
            }
            if ($value instanceof \UnitEnum) {
                return ['enum', $value::class, $value->name];
            }
            if ($value instanceof \Closure) {
                return $this->closure($value, $at);
            }
            if ($value instanceof \WeakMap) {
                return ['new', $value::class];   // it held nothing: whoever fills it does so on each thread
            }
            $class = new \ReflectionClass($value);
            if ($class->isAnonymous()) {
                throw new NotCopied("$at: an object of a class with no name, at {$class->getFileName()}:{$class->getStartLine()}, cannot be made on another thread. Give the class a name");
            }
            $except = [];
            if (\dirname((string) $class->getFileName()) === __DIR__ && !$value instanceof \Throwable) {
                $copied = $class->getAttributes(Copied::class)[0] ?? null;
                if ($copied === null) {
                    throw new NotCopied("$at: a {$class->getName()} belongs to the program's thread. " . (method_exists($value, 'named')
                        ? "Give it a name, {$class->getShortName()}::named('...'), and all threads share it"
                        : 'Make it in the handler'));
                }
                $except = $copied->newInstance()->except;
            }
            for ($of = $class; $of !== false && !$of->isInternal(); $of = $of->getParentClass());
            if ($of !== false && $of->getName() !== \stdClass::class) {
                return $this->internal($value, $class, $of, $at);
            }
            return ['object', $class->getName(), $this->properties($value, $class, $except, $at)];
        }

        /**
         * An object of a class of PHP's own, or of one that extends it: PHP
         * says itself what it is made of, where it can be copied at all.
         *
         * @return list<mixed>
         */
        private function internal(object $value, \ReflectionClass $class, \ReflectionClass $of, string $at): array
        {
            try {
                if ($of->hasMethod('__serialize') && $of->hasMethod('__unserialize') && !$class->isFinal()) {
                    return ['internal', $class->getName(), $of->getName(), $this->put($of->getMethod('__serialize')->invoke($value), $at)];
                }
                return ['serialized', serialize($value)];
            } catch (NotCopied $e) {
                throw $e;
            } catch (\Throwable) {
                throw new NotCopied("$at: a {$class->getName()} belongs to the program's thread. Open it in the handler, or let a Cairo\\Pool open one for each thread");
            }
        }

        /**
         * @param list<string> $except
         * @return array<string, array<string, mixed>> by the class that declares them, '' for those that none does
         */
        private function properties(object $value, \ReflectionClass $class, array $except, string $at): array
        {
            $all = [];
            for ($c = new \ReflectionObject($value); $c !== false; $c = $c->getParentClass()) {
                foreach ($c->getProperties() as $p) {
                    $declared = $p->isDefault();
                    if ($p->isStatic() || $declared && $p->class !== $c->getName() || \in_array($p->name, $except, true)) {
                        continue;
                    }
                    $hooked = PHP_VERSION_ID >= 80400 && $p->hasHooks();
                    if ($hooked && $p->isVirtual() || !$p->isInitialized($value)) {
                        continue;
                    }
                    $in = \dirname((string) $class->getFileName()) === __DIR__ ? $at : self::within($at, $class->getName() . '::$' . $p->name);
                    $all[$declared ? $c->getName() : ''][$p->name] = $this->put($hooked ? $p->getRawValue($value) : $p->getValue($value), $in);
                }
            }
            return $all;
        }

        /** Where a value is that $at led to: from the handler straight to the object that has it. */
        private static function within(string $at, string $place): string
        {
            $end = strpos($at, ', in ');
            return ($end === false ? $at : substr($at, 0, $end)) . ", in $place";
        }

        /** @return list<mixed> */
        private function closure(\Closure $closure, string $at): array
        {
            $f = new \ReflectionFunction($closure);
            $class = $f->getClosureScopeClass();
            $scope = $class?->getName();
            $self = $f->getClosureThis();
            if (!str_contains($f->getName(), '{closure')) {
                return ['callable', $this->put($self, $at), $scope, $f->getName()];
            }
            $file = (string) $f->getFileName();
            $own = \dirname($file) === __DIR__;
            if (!$own) {
                $at = "the handler at $file:{$f->getStartLine()}";
                if (!MainCode::ofProgram($file)) {
                    throw new NotCopied("$at: a closure of eval()'d code cannot be made on another thread. Write it in a file");
                }
                if ($class?->isAnonymous()) {
                    throw new NotCopied("$at: a closure of a class with no name cannot be made on another thread. Give the class a name");
                }
                $this->files[$file] = true;
            }
            $place = \cairo_code_of($closure);
            [$references, $variables] = array_splice($place, 1, 2);
            foreach ($references as $name) {
                if ($variables[$name] !== $closure) {   // one that calls itself has only itself there
                    throw new NotCopied("$at: \$$name is used by reference, and the threads share no variables. Use Cairo\\Sync\\Atomic::named(), Map::named() or Channel::named()");
                }
            }
            $packed = [];
            foreach ($variables as $name => $value) {
                $packed[$name] = $this->put($value, $own ? $at : "$at: \$$name");
            }
            return ['closure', $file, $scope, $this->put($self, $own ? $at : "$at: \$this"), $place, $packed];
        }
    }

    /** @internal the other side: what was packed, on its thread */
    final class MainObjects
    {
        /** @var array<int, object> */
        private array $made = [];
        /** @var list<\Closure(): void> what gives the objects that were made what they hold */
        private array $empty = [];

        /** @param array<int, list<mixed>> $objects */
        public function __construct(private readonly array $objects)
        {
        }

        public function get(mixed $packed): mixed
        {
            $value = $this->value($packed);
            $this->fillDownTo(0);
            return $value;
        }

        /** Gives the objects that were made last what they hold, until $left of them have nothing yet. */
        private function fillDownTo(int $left): void
        {
            while (\count($this->empty) > $left) {
                array_pop($this->empty)();
            }
        }

        private function value(mixed $packed): mixed
        {
            if (!\is_array($packed)) {
                return $packed;
            }
            return $packed[0] === 'a' ? array_map($this->value(...), $packed[1]) : $this->made[$packed[1]] ??= $this->make($this->objects[$packed[1]]);
        }

        /**
         * An object, with nothing in it yet: what it holds can lead back to
         * it.
         *
         * @param list<mixed> $packed
         */
        private function make(array $packed): object
        {
            switch ($packed[0]) {
                case 'named':
                    return ($packed[1])(...$packed[2]);
                case 'enum':
                    return \constant($packed[1] . '::' . $packed[2]);
                case 'new':
                    return new $packed[1]();
                case 'serialized':
                    return unserialize($packed[1]);
                case 'callable':
                    return self::callable($this->value($packed[1]), $packed[2], $packed[3]);
                case 'closure':
                    [, $file, $scope, $self, $place, $variables] = $packed;
                    $closure = \cairo_code_closure($file, $scope, $this->value($self), ...$place)
                        ?? throw new ProgramChanged("$file has not the handlers any more that the program made");
                    $this->empty[] = fn () => \cairo_code_variables($closure, array_map($this->value(...), $variables));
                    return $closure;
                case 'internal':
                    $object = (new \ReflectionClass($packed[1]))->newInstanceWithoutConstructor();
                    $this->empty[] = function () use ($object, $packed): void {
                        // PHP's own code reads what it is given at once: the
                        // dates of a DatePeriod have to be dates by then.
                        $left = \count($this->empty);
                        $data = $this->value($packed[3]);
                        $this->fillDownTo($left);
                        (new \ReflectionMethod($packed[2], '__unserialize'))->invoke($object, $data);
                    };
                    return $object;
            }
            $object = (new \ReflectionClass($packed[1]))->newInstanceWithoutConstructor();
            $this->empty[] = function () use ($object, $packed): void {
                foreach ($packed[2] as $class => $properties) {
                    self::fill($object, $class, array_map($this->value(...), $properties));
                }
            };
            return $object;
        }

        /** @param array<string, mixed> $properties those that $class declares */
        private static function fill(object $object, string $class, array $properties): void
        {
            $set = static function (object $object, array $properties) use ($class): void {
                foreach ($properties as $name => $value) {
                    if (PHP_VERSION_ID >= 80400 && $class !== '' && ($p = new \ReflectionProperty($class, $name))->hasHooks()) {
                        $p->setRawValue($object, $value);
                    } else {
                        $object->$name = $value;
                    }
                }
            };
            ($class === '' ? $set : \Closure::bind($set, null, $class))($object, $properties);
        }

        private static function callable(?object $self, ?string $class, string $name): \Closure
        {
            if ($class === null) {
                return (new \ReflectionFunction($name))->getClosure();
            }
            return method_exists($class, $name)
                ? (new \ReflectionMethod($class, $name))->getClosure($self)
                : \Closure::fromCallable([$self ?? $class, $name]);   // __call()
        }
    }
}
