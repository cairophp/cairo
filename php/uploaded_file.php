<?php

// Cairo\Http\UploadedFile: a file of a multipart/form-data request, as
// Request::file() and files() give it. Loaded on first use.

declare(strict_types=1);

namespace Cairo\Http {

    /**
     * A file from a multipart/form-data request. Its temporary file is removed
     * after the request unless moved with moveTo() (or move_uploaded_file()).
     */
    final class UploadedFile
    {
        public readonly string $field;
        /** The client's file name, without directories. */
        public readonly string $name;
        public readonly string $type;
        public readonly int $size;
        public readonly string $path;
        /** One of PHP's UPLOAD_ERR_* codes. */
        public readonly int $error;

        /** @internal */
        public function __construct(array $f)
        {
            $this->field = (string) $f['field'];
            $this->name = (string) $f['name'];
            $this->type = (string) $f['type'];
            $this->size = (int) $f['size'];
            $this->path = (string) $f['tmp_name'];
            $this->error = (int) $f['error'];
        }

        public function ok(): bool
        {
            return $this->error === UPLOAD_ERR_OK;
        }

        public function contents(): string
        {
            return $this->ok() ? (string) file_get_contents($this->path) : '';
        }

        /** Moves the file to $target, as move_uploaded_file() does; throws when it cannot. */
        public function moveTo(string $target): void
        {
            if (!$this->ok() || !@\move_uploaded_file($this->path, $target)) {
                throw new \RuntimeException("cannot move upload {$this->name} to {$target}");
            }
        }
    }
}
