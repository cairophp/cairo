<?php

// Cairo\Http\Request: a request as a handler gets it.

declare(strict_types=1);

namespace Cairo\Http {

    final class Request
    {
        /** @internal */
        private ?array $form = null;

        /** @var ?array<int|string, mixed> the query string, parsed at its first use */
        private ?array $query = null;

        public function __construct(private readonly array $event)
        {
        }

        /** @internal the request as Go sent it */
        public function event(): array
        {
            return $this->event;
        }

        public function method(): string
        {
            return $this->event['method'];
        }

        /** The path, decoded ("/a b" for /a%20b). REQUEST_URI has it as the client wrote it. */
        public function path(): string
        {
            return $this->event['path'];
        }

        /** A route parameter, decoded. A path that puts a slash into one of a single part, or ".." into any, is a 404. */
        public function param(string $name): ?string
        {
            return $this->event['params'][$name] ?? null;
        }

        public function query(string $name): ?string
        {
            if ($this->query === null) {
                parse_str($this->event['query'] ?? '', $query);
                $this->query = $query;
            }
            $value = $this->query[$name] ?? null;
            return is_string($value) ? $value : null;
        }

        public function header(string $name): ?string
        {
            $headers = $this->event['headers'] ?? [];
            // Go sends the names in their canonical form ("Content-Type"),
            // which is how most code asks for them.
            if (isset($headers[$name])) {
                return $headers[$name][0] ?? null;
            }
            foreach ($headers as $key => $values) {
                if (strcasecmp((string) $key, $name) === 0) {
                    return $values[0] ?? null;
                }
            }
            return null;
        }

        /** The request's protocol: "HTTP/1.1" or "HTTP/2.0". */
        public function protocol(): string
        {
            return (string) ($this->event['proto'] ?? 'HTTP/1.1');
        }

        /**
         * Whether the request came to Cairo over TLS. Behind a proxy that
         * ends TLS itself this is false: read the header the proxy sets.
         */
        public function secure(): bool
        {
            return !empty($this->event['tls']);
        }

        public function body(): string
        {
            return (string) ($this->event['body'] ?? '');
        }

        /**
         * The next piece of the body, of $max bytes at most (1 MiB at most),
         * on a route with streamBody(); null once the client has sent
         * it all. Waits, its fiber only, for the client to send.
         *
         *     while (($piece = $req->read()) !== null) {
         *         fwrite($file, $piece);
         *     }
         *
         * @throws \Cairo\Context\Canceled the client has gone
         * @throws \RuntimeException the body cannot be read: its route has no streamBody()
         */
        public function read(int $max = 65536): ?string
        {
            return \Cairo\Internal\Go::call('http.body.read', ['max' => $max]);
        }

        /**
         * Sends 103 Early Hints ahead of the response, so that the browser
         * can start on what the page needs while the handler makes it:
         *
         *     $req->earlyHints(['Link' => '</app.css>; rel=preload; as=style']);
         *
         * @param array<string, string|list<string>> $headers
         */
        public function earlyHints(array $headers): void
        {
            $lists = [];
            foreach ($headers as $name => $value) {
                $lists[(string) $name] = array_map('strval', (array) $value);
            }
            \Cairo\Internal\Go::call('http.hints', ['status' => 103, 'headers' => $lists]);
        }

        public function json(): mixed
        {
            return json_decode($this->body(), true, 512, JSON_THROW_ON_ERROR);
        }

        /**
         * The form fields of a urlencoded or multipart/form-data body, nested
         * by PHP's bracket rules ("tags[]", "a[b]"), like $_POST.
         */
        public function form(): array
        {
            return $this->form ??= \Cairo\Internal\Form::fields($this->event);
        }

        /** The first uploaded file sent as $field (or "$field[]"), if any. */
        public function file(string $field): ?UploadedFile
        {
            foreach ($this->files() as $file) {
                if ($file->field === $field || $file->field === $field . '[]') {
                    return $file;
                }
            }
            return null;
        }

        /** @return list<UploadedFile> every file part, in request order */
        public function files(): array
        {
            return array_map(static fn (array $f): UploadedFile => new UploadedFile($f), $this->event['files'] ?? []);
        }
    }
}
