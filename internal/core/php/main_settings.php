<?php
/**
 * What PHP's extensions keep for a whole thread and a program sets with a
 * function of theirs: its handlers, on the other threads, run with it too
 * (main_state.php).
 */

declare(strict_types=1);

namespace Cairo\Internal {

    /** @internal */
    final class MainSettings
    {
        /** Functions that tell a setting when they are called with nothing, and set it otherwise. */
        private const FUNCTIONS = [
            'mb_internal_encoding', 'mb_substitute_character', 'mb_language', 'mb_detect_order',
            'libxml_use_internal_errors',
        ];

        /** @return array<string, mixed> by function: what it tells here */
        public static function functions(): array
        {
            $set = [];
            foreach (array_filter(self::FUNCTIONS, \function_exists(...)) as $name) {
                $set[$name] = $name();
            }
            return $set;
        }

        /** @param array<string, mixed> $set what functions() told on another thread */
        public static function call(array $set): void
        {
            foreach ($set as $name => $value) {
                if ($name() !== $value) {
                    $name($value);
                }
            }
        }

        /**
         * The stream wrappers and filters that the program registered. One
         * that a file of Composer's registers is there on each thread already.
         *
         * @param array{array<string, array{class-string, int}>, array<string, class-string>} $registered cairo_registered()
         */
        public static function register(array $registered): void
        {
            [$wrappers, $filters] = $registered;
            [$had] = \cairo_registered();
            foreach ($wrappers as $name => [$class, $flags]) {
                if (($had[$name][0] ?? null) === $class) {
                    continue;
                }
                if (\in_array($name, stream_get_wrappers(), true)) {
                    stream_wrapper_unregister($name);   // PHP's own, as the program did
                }
                stream_wrapper_register($name, $class, $flags);
            }
            foreach (array_diff_key($filters, array_flip(stream_get_filters())) as $name => $class) {
                stream_filter_register($name, $class);
            }
        }

        /** All of these join what the program's threads get of it (Main::also()). */
        public static function join(): void
        {
            Main::also('settings of PHP\'s extensions', self::functions(...), self::call(...));
            Main::also('stream wrappers and filters', static fn (): array => \cairo_registered(), self::register(...));
            // Whether code of the app keeps XML from loading files is a rule of its
            // security: no thread may be without it.
            Main::also('the entity loader of libxml', static fn (): mixed => \function_exists('libxml_get_external_entity_loader') ? libxml_get_external_entity_loader() : null,
                static fn (callable $loader): bool => libxml_set_external_entity_loader($loader));
            Main::also('the default options of streams', static fn (): ?array => stream_context_get_options(stream_context_get_default()) ?: null,
                static fn (array $options): mixed => stream_context_set_default($options));
            Main::also('mysqli_report()', static fn (): ?int => class_exists('mysqli_driver', false) ? (new \mysqli_driver())->report_mode : null,
                static fn (int $mode): bool => mysqli_report($mode));
        }
    }
}
