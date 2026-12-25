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
         * A field's name is the client's: every byte of it is encoded, so
         * that none is a separator to parse_str(), which then reads the
         * brackets by PHP's own rules and to PHP's own depth.
         */
        public static function superglobal(array $files): array
        {
            $pairs = [];
            foreach ($files as $f) {
                $field = (string) $f['field'];
                $i = strpos($field, '[');
                $base = $i === false ? $field : substr($field, 0, $i);
                $rest = $i === false ? '' : substr($field, $i);
                if ($base === '') {
                    continue;
                }
                foreach (['name', 'full_path', 'type', 'tmp_name', 'error', 'size'] as $key) {
                    $pairs[] = urlencode($base) . '[' . $key . ']' . urlencode($rest) . '=' . urlencode((string) $f[$key]);
                }
            }
            parse_str(implode('&', $pairs), $out);
            foreach ($out as &$entry) {
                foreach (['error', 'size'] as $key) {
                    if (is_array($entry[$key] ?? null)) {
                        array_walk_recursive($entry[$key], static function (&$v): void { $v = (int) $v; });
                    } elseif (isset($entry[$key])) {
                        $entry[$key] = (int) $entry[$key];
                    }
                }
            }
            unset($entry);
            return $out;
        }

        /**
         * $values by their form fields, as PHP nests them: "doc" gives
         * ['doc' => $value], "docs[]" gives ['docs' => [$value]]. PHP reads
         * the names, so a client nests no deeper than it lets a form.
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

        public static function move(string $from, string $to): bool
        {
            if (!self::isUpload($from)) {
                return false;
            }
            if (!@rename($from, $to)) {
                if (!@copy($from, $to)) {
                    return false;
                }
                @unlink($from);
            }
            @chmod($to, 0666 & ~umask());
            unset(self::$uploads[$from]);
            return true;
        }
    }
}
