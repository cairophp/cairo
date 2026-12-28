<?php
/**
 * Form bodies and uploaded files of HTTP requests.
 */

declare(strict_types=1);

namespace Cairo\Internal {

    /** Form bodies and uploads: $_POST/$_FILES shapes and move_uploaded_file(). */
    final class Form
    {
        /** @var array<string, int> temporary files of requests in flight on this thread, each with its request's id */
        private static array $uploads = [];

        public static function fields(array $event): array
        {
            $fields = [];
            if (isset($event['form'])) {
                $fields = self::tree($event['form']);
            } else {
                // PHP keeps a name that is a whole number as an integer key.
                foreach ($event['headers'] ?? [] as $name => $values) {
                    if (strcasecmp((string) $name, 'Content-Type') === 0
                        && str_starts_with(strtolower((string) ($values[0] ?? '')), 'application/x-www-form-urlencoded')) {
                        parse_str((string) ($event['body'] ?? ''), $fields);
                    }
                }
            }
            return $fields;
        }

        /**
         * PHP's $_FILES layout: "doc" gives $_FILES['doc']['name'], "docs[]"
         * gives $_FILES['docs']['name'][0], "a[b]" gives $_FILES['a']['name']['b'].
         */
        public static function superglobal(array $files): array
        {
            $out = [];
            // One key at a time: parse_str() reads max_input_vars values at
            // most, and a file has six.
            foreach (['name', 'full_path', 'type', 'tmp_name', 'error', 'size'] as $key) {
                $values = [];
                foreach ($files as $f) {
                    $base = strstr($f['field'] . '[', '[', true);
                    $values[] = [$base . '[' . $key . ']' . substr($f['field'], \strlen($base)), $f[$key]];
                }
                foreach (self::tree($values) as $name => $entry) {
                    $out[$name][$key] = $entry[$key];
                }
            }
            return $out;
        }

        /**
         * $values by their form fields, as PHP nests them: "doc" gives
         * ['doc' => $value], "docs[]" gives ['docs' => [$value]]. A name is
         * the client's: every byte of it is encoded, so that none is a
         * separator to parse_str(), which then reads the brackets by PHP's
         * own rules and to PHP's own depth.
         * @param list<array{string, mixed}> $values each a field and its value
         * @return array<int|string, mixed>
         */
        public static function tree(array $values): array
        {
            $pairs = [];
            foreach ($values as $i => [$field]) {
                $pairs[] = urlencode($field) . '=' . $i;
            }
            parse_str(implode('&', $pairs), $tree);
            array_walk_recursive($tree, static function (&$leaf) use ($values): void { $leaf = $values[(int) $leaf][1]; });
            return $tree;
        }

        /** @param list<array{tmp_name: string}> $files of request $request */
        public static function track(array $files, int $request): void
        {
            foreach ($files as $f) {
                if ($f['tmp_name'] !== '') {
                    self::$uploads[$f['tmp_name']] = $request;
                }
            }
        }

        /** @param list<array{tmp_name: string}> $files */
        public static function untrack(array $files): void
        {
            foreach ($files as $f) {
                unset(self::$uploads[$f['tmp_name']]);
            }
        }

        /**
         * Whether $path is a file that came with the request that asks.
         * Not with another one that the thread serves meanwhile: a request
         * could then move the upload of a stranger.
         */
        public static function isUpload(string $path): bool
        {
            return (self::$uploads[$path] ?? null) === \Cairo\Context::current()->requestId;
        }

        /**
         * What follows a move by move_uploaded_file() (upload_move.c, which
         * moves an upload as PHP's own function does and gives the file the
         * mode of a file the app made): $from is no upload any more.
         */
        public static function moved(string $from): void
        {
            unset(self::$uploads[$from]);
        }
    }
}
