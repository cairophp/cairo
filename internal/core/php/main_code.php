<?php
/**
 * A program's servers on the threads that answer their requests. PHP threads
 * share no memory, and the program's file runs once, on a thread of its own:
 * at its first serve() that thread packs its servers, with everything that
 * their handlers lead to (main_values.php) and what the program set for its
 * whole thread (main_state.php). Every other thread loads the program's
 * files without running them (cairo_code_load() in maincode.c) and unpacks
 * its own copy.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\App;

    /** @internal the program's files are not the ones that it was packed from: it has to start anew */
    final class ProgramChanged extends \RuntimeException
    {
    }

    /** @internal */
    final class MainCode
    {
        /** What a thread needs of the program: its servers ($app; null: no thread but the program's own answers), its code and its state. */
        public static function pack(?App $app, string $program): string
        {
            $values = new MainValues();
            $servers = $values->put($app, 'a server');
            $state = MainState::give($values);
            if ($app !== null && $state['left'] !== []) {
                \cairo_log('cairo: the request threads start without what belongs to the program\'s thread: ' . implode('; ', array_slice($state['left'], 0, 10)));
            }
            $functions = [];
            $files = $values->files + [$program => true];
            foreach (get_defined_functions()['user'] as $name) {
                $f = new \ReflectionFunction($name);
                if (self::ofProgram($file = $f->getFileName())) {
                    $functions[$name] = $f->getStartLine();
                    $files[$file] = true;
                }
            }
            $classes = self::classes();
            foreach ([...array_keys($files), ...array_column($classes, 0)] as $file) {
                $versions[$file] ??= self::version($file);
            }
            $versions[$program] = Main::$version;
            return serialize([
                'mode' => $app === null ? 'fibers' : Main::modeOf($app),
                'servers' => $servers,
                'state' => $state,
                'objects' => $values->objects(),
                'composer' => self::composer(),
                'classes' => $classes,
                'functions' => $functions,
                'files' => array_keys($files),
                'versions' => $versions,
            ]);
        }

        /** The servers, on another thread, which has the program's code and state then. */
        public static function unpack(string $packed): App
        {
            $program = unserialize($packed);
            MainState::constants($program['state']['constants']);
            // Composer's files run, as on any thread: what they load says for
            // itself what a thread needs of it. Constants that the program has
            // of them are there already.
            \cairo_code_keep(true);   // a handler can be made in one of them
            set_error_handler(static fn (int $level, string $message): bool => str_ends_with($message, ' already defined') || str_contains($message, ' already defined, '), E_WARNING);
            Main::$copies = true;
            Main::$copiedMode = $program['mode'];
            foreach ($program['composer'] as $file) {
                required($file);
            }
            Main::$copies = false;
            restore_error_handler();
            $lines = array_column($program['classes'], 1, 2);
            $load = static function (string $file) use ($lines, $program): void {
                // A handler is found by its line, where a file that changed has another.
                if (self::version($file) !== $program['versions'][$file] || !\cairo_code_load($file, $lines, $program['functions'])) {
                    throw new ProgramChanged("$file has changed since the program loaded it");
                }
            };
            spl_autoload_register(static function (string $class) use ($load, $program): void {
                [$file, , $name] = $program['classes'][$class = strtolower($class)] ?? [null, 0, ''];
                if ($file === null) {
                    return;
                }
                $load($file);
                if (!class_exists($name, false) && !interface_exists($name, false) && !trait_exists($name, false)) {
                    \cairo_code_declare($file, $lines, $program['functions']);   // a function of the file declared it
                }
                if ($name !== $class && class_exists($name)) {
                    class_alias($name, $class);
                }
            });
            foreach ($program['files'] as $file) {
                $load($file);
            }
            if (array_filter(array_keys($program['functions']), static fn (string $name): bool => !\function_exists($name)) !== []) {
                foreach ($program['files'] as $file) {
                    \cairo_code_declare($file, $lines, $program['functions']);
                }
            }
            $objects = new MainObjects($program['objects']);
            MainState::take($program['state'], $objects);
            $app = $objects->get($program['servers']) ?? new App();
            \cairo_code_keep(false);
            return $app;
        }

        /** What tells a file's code from any other: its time does not, for two versions of one second. */
        public static function version(string $file): string
        {
            return (string) @hash_file('xxh128', $file);
        }

        /** Whether $file is the program's: not Cairo's own and not PHP's (false), nor the text of an eval(). */
        public static function ofProgram(string|false $file): bool
        {
            return $file !== false && \dirname($file) !== __DIR__ && !str_ends_with($file, "eval()'d code");
        }

        /**
         * The classes that the program has by now, by their names in small
         * letters: the file, the line and the name in small letters that the
         * file has it under (another one for a class_alias()).
         *
         * @return array<string, array{string, int, string}>
         */
        private static function classes(): array
        {
            $classes = [];
            foreach ([...get_declared_classes(), ...get_declared_interfaces(), ...get_declared_traits()] as $name) {
                $class = new \ReflectionClass($name);
                if (self::ofProgram($file = $class->getFileName()) && !$class->isAnonymous()) {
                    $classes[strtolower($name)] = [$file, (int) $class->getStartLine(), strtolower($class->getName())];
                }
            }
            return $classes;
        }

        /** @return list<string> the autoload.php files of Composer that the program included */
        private static function composer(): array
        {
            $included = get_included_files();
            return array_values(array_filter($included, static fn (string $file): bool => basename($file) === 'autoload.php'
                && \in_array(\dirname($file) . '/composer/autoload_real.php', $included, true)));
        }
    }

    /** Runs $file, outside every class. */
    function required(string $file): void
    {
        require_once $file;
    }
}
