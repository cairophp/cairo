<?php

declare(strict_types=1);

/**
 * A package that registers with the thread once and remembers it in a
 * static: a stream wrapper, a stream filter and a class alias. Each app's
 * world starts with $registered as declared, so each app registers again,
 * and the thread already has the names: on a thread with worlds that is a
 * success.
 */
final class Package
{
    public static bool $registered = false;

    /** Whether this call registered: true once in each app. */
    public static function boot(): bool
    {
        if (self::$registered) {
            return false;
        }
        self::$registered = stream_wrapper_register('pkg', PackageStream::class)
            && stream_filter_register('pkg.upper', PackageUpper::class)
            && class_alias(PackageStream::class, 'PkgStream');
        return self::$registered;
    }
}

/** pkg://text reads as "text". */
final class PackageStream
{
    /** @var resource|null */
    public $context;
    private string $left = '';

    public function stream_open(string $path): bool
    {
        $this->left = substr($path, strlen('pkg://'));
        return true;
    }

    public function stream_read(int $count): string
    {
        $piece = substr($this->left, 0, $count);
        $this->left = substr($this->left, strlen($piece));
        return $piece;
    }

    public function stream_eof(): bool
    {
        return $this->left === '';
    }

    /** @return array<string, int> */
    public function stream_stat(): array
    {
        return [];
    }
}

final class PackageUpper extends php_user_filter
{
    /** @param resource $in @param resource $out */
    public function filter($in, $out, &$consumed, bool $closing): int
    {
        while ($bucket = stream_bucket_make_writeable($in)) {
            $bucket->data = strtoupper($bucket->data);
            $consumed += $bucket->datalen;
            stream_bucket_append($out, $bucket);
        }
        return PSFS_PASS_ON;
    }
}

/** Another class, which the names above do not stand for. */
final class PackageOther extends php_user_filter
{
    /** @var resource|null */
    public $context;
}
