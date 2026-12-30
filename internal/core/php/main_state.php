<?php
/**
 * What a program sets for its whole thread, which its handlers read without
 * holding it: constants, static properties, globals, the environment, the
 * error handler, class loaders, and what PHP's extensions keep for a thread
 * (main_settings.php). The other threads get it with the program's code
 * (main_code.php). Its ini settings and working directory go with them
 * in C (cairo_code_put()).
 *
 * What cannot be copied stays with the program and is named in the log: it
 * may well be something that no handler uses.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\RequestLocal;

    /** @internal */
    final class MainState
    {
        /** What $_SERVER says of the program itself, and of its start. */
        private const PROGRAM = ['argv' => 0, 'argc' => 0, 'REQUEST_TIME' => 0, 'REQUEST_TIME_FLOAT' => 0, 'PHP_SELF' => 0, 'SCRIPT_NAME' => 0, 'SCRIPT_FILENAME' => 0, 'PATH_TRANSLATED' => 0, 'DOCUMENT_ROOT' => 0];

        /** @var list<string> where a value is that the threads do without */
        private array $left = [];

        private function __construct(private readonly MainValues $values)
        {
        }

        /** @return array<string, mixed> */
        public static function give(MainValues $values): array
        {
            MainSettings::join();
            $s = new self($values);
            $registered = class_exists(RequestLocal::class, false) ? array_keys(RequestLocal::registered()) : [];
            return [
                'constants' => $s->constantsOf(),
                'statics' => $s->statics(),
                'registered' => array_map(static fn (string $static): array => explode('::$', $static), $registered),
                'globals' => $s->globals(),
                'server' => $s->put(array_diff_key($_SERVER, self::PROGRAM), '$_SERVER'),
                'env' => $s->put($_ENV, '$_ENV'),
                'loaders' => $s->loaders(),
                'errors' => $s->put(\cairo_error_handler(), 'the error handler'),
                'more' => $s->more(),
                'time_zone' => date_default_timezone_get(),
                'left' => $s->left,
            ];
        }

        /**
         * The program's constants, but for those with an object, which need
         * the program's classes first: take() has them.
         *
         * @param array<string, mixed> $constants
         */
        public static function constants(array $constants): void
        {
            foreach ($constants as $name => $value) {
                if (!\is_array($value)) {
                    \define($name, $value);
                }
            }
        }

        /** @param array<string, mixed> $state what give() returned, on another thread */
        public static function take(array $state, MainObjects $objects): void
        {
            date_default_timezone_set($state['time_zone']);
            foreach ($state['constants'] as $name => $value) {
                \defined($name) || \define($name, $objects->get($value));
            }
            foreach ($state['loaders'] as $loader) {
                spl_autoload_register($objects->get($loader));
            }
            $_SERVER = $objects->get($state['server']) + $_SERVER;
            $_ENV = $objects->get($state['env']) ?? [];
            foreach ($state['statics'] as [$class, $name, $value]) {
                (new \ReflectionProperty($class, $name))->setValue(null, $objects->get($value));
            }
            foreach ($state['registered'] as [$class, $name]) {
                RequestLocal::register($class, $name);
            }
            foreach ($state['globals'] as $name => $value) {
                $GLOBALS[$name] = $objects->get($value);
            }
            MainSettings::join();
            foreach ($state['more'] as $name => $value) {
                Main::$also[$name][1]($objects->get($value));
            }
            if ($state['errors'] !== null) {
                set_error_handler(...$objects->get($state['errors']));
            }
        }

        private function put(mixed $value, string $at): mixed
        {
            $packed = null;
            if (!$this->values->may($value, $at, $packed)) {
                $this->left[] = $at . (\is_object($value) ? ' (' . $value::class . ')' : '');
            }
            return $packed;
        }

        /** @return array<string, mixed> what the extensions keep for a thread */
        private function more(): array
        {
            $more = [];
            foreach (Main::$also as $name => [$give]) {
                $more[$name] = $this->put($give(Main::$app), $name);
            }
            return array_filter($more, static fn (mixed $packed): bool => $packed !== null);
        }

        /** @return array<string, mixed> */
        private function constantsOf(): array
        {
            $constants = [];
            foreach (get_defined_constants(true)['user'] ?? [] as $name => $value) {
                // An open file is one that `cairo run` made for the program: STDIN and its kin.
                if (!\is_resource($value) && $this->values->may($value, $name, $packed)) {
                    $constants[$name] = $packed;
                }
            }
            return $constants;
        }

        /**
         * The static properties that are not as their classes declare them.
         *
         * @return list<array{string, string, mixed}>
         */
        private function statics(): array
        {
            $statics = [];
            foreach (get_declared_classes() as $name) {
                $class = new \ReflectionClass($name);
                if (!MainCode::ofProgram($class->getFileName()) || $class->isAnonymous() || str_starts_with($name, 'Composer\\Autoload\\')) {
                    continue;
                }
                $declared = $class->getDefaultProperties();
                foreach ($class->getProperties(\ReflectionProperty::IS_STATIC) as $p) {
                    if ($p->class !== $class->getName() || !$p->isInitialized()) {
                        continue;
                    }
                    $value = $p->getValue();
                    if (\array_key_exists($p->name, $declared) && $declared[$p->name] === $value) {
                        continue;
                    }
                    if ($this->values->may($value, "$name::\${$p->name}", $packed)) {
                        $statics[] = [$p->class, $p->name, $packed];
                    } else {
                        $this->left[] = "$name::\${$p->name}";
                    }
                }
            }
            return $statics;
        }

        /**
         * Every variable of the program's file is a global. Only those that
         * a function of the program names as one are for its handlers.
         *
         * @return array<string, mixed>
         */
        private function globals(): array
        {
            $names = [];
            foreach (get_included_files() as $file) {
                if (MainCode::ofProgram($file) && stripos($code = (string) file_get_contents($file), 'global') !== false) {
                    $names += self::globalsIn(\PhpToken::tokenize($code));
                }
            }
            $globals = [];
            foreach (array_intersect_key($GLOBALS, $names) as $name => $value) {
                if ($this->values->may($value, "\$GLOBALS['$name']", $packed)) {
                    $globals[$name] = $packed;
                } else {
                    $this->left[] = "\$GLOBALS['$name']";
                }
            }
            return $globals;
        }

        /**
         * @param list<\PhpToken> $tokens
         * @return array<string, true> the names in `global $a, $b;` and in $GLOBALS['a']
         */
        private static function globalsIn(array $tokens): array
        {
            $names = [];
            $list = false;   // inside a `global` statement
            $key = 0;        // tokens until the key of a $GLOBALS[...]
            foreach ($tokens as $token) {
                if ($token->isIgnorable()) {
                    continue;
                }
                if ($token->id === T_GLOBAL) {
                    $list = true;
                } elseif ($token->id === T_VARIABLE && $list) {
                    $names[substr($token->text, 1)] = true;
                } elseif ($token->id === T_VARIABLE && $token->text === '$GLOBALS') {
                    $key = 3;
                } elseif ($token->id === T_CONSTANT_ENCAPSED_STRING && $key === 1) {
                    $names[substr($token->text, 1, -1)] = true;
                } elseif ($token->text === ';') {
                    $list = false;
                }
                $key = max(0, $key - 1);
            }
            return $names;
        }

        /**
         * The program's own class loaders. Composer's comes with its files,
         * and Cairo's is there.
         *
         * @return list<mixed>
         */
        private function loaders(): array
        {
            $loaders = [];
            foreach (spl_autoload_functions() as $loader) {
                $of = \is_array($loader) ? (\is_object($loader[0]) ? $loader[0]::class : $loader[0]) : null;
                if ($of === 'Composer\Autoload\ClassLoader'
                    || $loader instanceof \Closure && !MainCode::ofProgram((new \ReflectionFunction($loader))->getFileName())) {
                    continue;
                }
                $packed = $this->put($loader, 'a class loader');
                if ($packed !== null) {
                    $loaders[] = $packed;
                }
            }
            return $loaders;
        }
    }
}
