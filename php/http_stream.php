<?php
/**
 * A streamed HTTP answer: Cairo\Http\Stream and Events, which a handler gets
 * from Response::stream() and Response::events(), and how the output of code
 * that answers with echo reaches the client (Cairo\Internal\HttpOutput).
 */

declare(strict_types=1);

namespace Cairo\Http {

    use Cairo\Context;
    use Cairo\Internal\Go;
    use Cairo\Internal\HttpOutput;

    /**
     * The body of an answer that is sent while its handler runs
     * (Response::stream()). The status and the headers are with the client
     * before the first write().
     */
    final class Stream
    {
        /** @internal */
        public function __construct(private readonly int $id)
        {
        }

        /**
         * @internal Begins the answer of the running request.
         *
         * @param array<string, string|list<string>> $headers
         */
        public static function open(int $status, array $headers): self
        {
            $lists = [];
            foreach ($headers as $name => $value) {
                $lists[(string) $name] = array_map('strval', (array) $value);
            }
            $stream = new self((int) Go::call('http.stream.open', ['status' => $status, 'headers' => $lists]));
            HttpOutput::$began[Context::current()->requestId] = HttpOutput::STREAMING;
            return $stream;
        }

        /**
         * Sends $bytes. It returns at once while Go has room for them, and
         * waits, its fiber only, behind a client that reads slowly. Pieces
         * written together leave together.
         *
         * @throws Context\Canceled the client has gone
         */
        public function write(string $bytes): void
        {
            if ($bytes === '') {
                return;
            }
            $queued = \cairo_http_send($this->id, $bytes);
            if ($queued === false) {
                $queued = Go::call('http.stream.write', ['id' => $this->id, 'data' => $bytes]) ? true : -1;
            }
            if ($queued !== true) {
                throw $queued === -2 ? new \LogicException('the answer has ended') : new Context\Canceled();
            }
        }
    }

    /**
     * The events of a Server-Sent Events answer (Response::events()), which a
     * browser reads with EventSource.
     */
    final class Events
    {
        /** @internal */
        public function __construct(private readonly Stream $out)
        {
        }

        /**
         * Sends one event. $event names it for addEventListener(); without
         * a name it is a "message". The browser sends the last $id it saw
         * as the Last-Event-ID header when it connects again.
         *
         * @throws Context\Canceled the client has gone
         */
        public function send(string $data, ?string $event = null, ?string $id = null): void
        {
            $lines = $event === null ? '' : 'event: ' . self::line($event) . "\n";
            if ($id !== null) {
                $lines .= 'id: ' . self::line($id) . "\n";
            }
            // Every line of the data is a field of its own.
            $data = strtr($data, ["\r\n" => "\ndata: ", "\r" => "\ndata: ", "\n" => "\ndata: "]);
            $this->out->write($lines . 'data: ' . $data . "\n\n");
        }

        /** A line that the browser ignores: what keeps a proxy from closing a quiet stream. */
        public function comment(string $text = ''): void
        {
            $this->out->write(': ' . self::line($text) . "\n\n");
        }

        /** Tells the browser how long to wait before it connects again. */
        public function retry(int $milliseconds): void
        {
            $this->out->write('retry: ' . max(0, $milliseconds) . "\n\n");
        }

        /** A value with a line break would begin a field of the sender's choosing. */
        private static function line(string $value): string
        {
            if (strpbrk($value, "\r\n") !== false) {
                throw new \ValueError('an event name, id or comment is one line');
            }
            return $value;
        }
    }
}

namespace Cairo\Internal {

    use Cairo\Context;
    use Cairo\Http;

    /**
     * What a handler writes with echo, on its way to the client: classic
     * PHP, where echo and header() are the answer, and a framework's
     * streamed response. http_stream.c takes the output and calls drain()
     * at flush(), and when it has grown large. In fiber mode it takes a
     * page from the handler's first echo on, and the object is made when
     * something asks for it (page()): most requests write nothing.
     */
    final class HttpOutput
    {
        public const STREAMING = 1;   // the head is with the client
        public const ANSWERED = 2;    // the whole answer is (fastcgi_finish_request())

        /** @var array<int, int> request id => how far its answer is, for HttpAnswer */
        public static array $began = [];

        /** @var ?\WeakMap<object, self> by the handler's own context, or by $stack */
        private static ?\WeakMap $of = null;
        /** What stands for the thread's own stack, where a classic request runs. */
        private static ?\stdClass $stack = null;

        public ?Http\Stream $stream = null;

        /** The output buffer that stands for the SAPI's in classic PHP; 0 without one. */
        private int $level = 0;
        /** Above which level the buffers end with the answer; null: they are the handler's to end. */
        private ?int $floor = null;

        /**
         * What classic PHP's answer holds before it streams, once its code has
         * closed the buffer that stands for the SAPI's (WordPress closes every
         * level at its end): a page goes whole, with its length.
         */
        private const CLASSIC_HOLD = 1 << 20;

        private static function key(): object
        {
            return \cairo_fiber_context(true) ?? (self::$stack ??= new \stdClass());
        }

        private function __construct()
        {
            self::$of ??= new \WeakMap();
            self::$of[self::key()] = $this;
        }

        /** The running handler's; null where what it writes is no answer. */
        public static function page(): ?self
        {
            $out = self::$of[self::key()] ?? null;
            if ($out === null && \cairo_request_takes_output()) {
                $out = new self();
                $out->floor = 0;
            }
            return $out;
        }

        /** Classic PHP: the running fiber's echo and header() are its answer. */
        public static function classic(): self
        {
            $out = new self();
            \cairo_http_capture(true, self::CLASSIC_HOLD);
            header_remove();
            http_response_code(200);
            // After the headers of the request before are gone: the cookie
            // of a session that session.auto_start begins is this answer's.
            \cairo_session_begin();
            ob_start();
            $out->level = ob_get_level();
            $out->floor = $out->level - 1;
            return $out;
        }

        /**
         * The running fiber's answer begins now, with this head, and what
         * $write echoes is its body: a framework's streamed response.
         *
         * @param array<string, string|list<string>> $headers
         * @param callable(): mixed $write
         */
        public static function send(int $status, array $headers, callable $write): void
        {
            $headers = self::beside($headers);
            $out = self::$of[self::key()] ?? null;
            if ($out !== null) {
                // Classic PHP has taken the fiber's output already, and ends it.
                $out->stream ??= Http\Stream::open($status, $headers);
                $write();
                return;
            }
            \cairo_request_stray();   // what a handler of fiber mode wrote before is not of this answer
            $out = new self();
            \cairo_http_capture(true);
            try {
                $out->stream = Http\Stream::open($status, $headers);
                $write();
            } finally {
                $rest = $out->end();
            }
            $out->stream->write($rest);
        }

        /**
         * The handler failed, and what it wrote is not sent. One that was
         * stopped at its deadline unwound as exit() does and ran no finally,
         * so what send() began for the fiber is still there too, and the next
         * request of the fiber would write into it.
         */
        public static function abandon(): void
        {
            self::page()?->leave();
        }

        /** @internal for http_stream.c: flush(), or the output has grown large */
        public static function drain(): void
        {
            $out = self::page();
            if ($out === null) {
                return;
            }
            if ($out->level !== 0 && ob_get_level() === $out->level) {
                ob_flush();   // down to http_stream.c, and PHP notes that headers were sent
            }
            $bytes = \cairo_http_captured();
            if ((self::$began[Context::current()->requestId] ?? 0) === self::ANSWERED) {
                return;
            }
            $out->stream ??= Http\Stream::open(...self::head());
            $out->stream->write($bytes);
        }

        /**
         * Stops taking the fiber's output and returns what was not sent.
         * Classic PHP ends as a script does: what it left in buffers of its
         * own is output too.
         */
        public function end(): string
        {
            $sent = '';
            try {
                $rest = $this->floor === null ? '' : \cairo_output_end($this->floor);
            } finally {
                $sent = $this->leave();
            }
            return $sent . $rest;   // what went down earlier (ob_flush(), a buffer the code closed) comes first
        }

        /**
         * Nothing of the answer's output stays with the fiber: a buffer that is
         * still open, because a callback of ob_start() threw or the handler was
         * stopped, would have this request's page in it for the next one.
         */
        private function leave(): string
        {
            unset(self::$of[self::key()]);
            if ($this->floor !== null && ob_get_level() > $this->floor) {
                \cairo_output_drop($this->floor);
            }
            $rest = \cairo_http_capture(false);
            \cairo_request_stray();   // nothing written from here on is a page's
            return $rest;
        }

        /**
         * fastcgi_finish_request(): the client gets the whole answer now, and
         * the handler runs on. False where echo is not the answer, for an
         * answer that has begun to stream, which ends with its handler, and
         * for a handler of fiber mode that used nothing of PHP's own to
         * answer: it is to return its answer yet.
         */
        public static function finish(): bool
        {
            $out = self::page();
            $id = Context::current()->requestId;
            if ($out === null || $out->floor === null || isset(self::$began[$id])) {
                if ($out !== null) {
                    self::drain();
                }
                return false;
            }
            if ($out->level === 0 && \cairo_request_used() === 0) {
                return false;
            }
            $rest = \cairo_output_end($out->floor);
            [$status, $headers] = self::head();
            self::$began[$id] = self::ANSWERED;
            Context::current()->markAnswered();
            \cairo_respond_http($id, $status, $headers, \cairo_http_captured() . $rest);
            return true;
        }

        /**
         * headers_send(): Early Hints (103) from the headers set with
         * header(), or the head of the answer itself.
         */
        public static function headersSend(int $status): int
        {
            if ($status >= 100 && $status < 200) {
                Go::call('http.hints', ['status' => $status, 'headers' => self::headers()]);
                return $status;
            }
            $out = self::page();
            if ($out !== null && $out->floor !== null && $out->stream === null) {
                http_response_code($status);
                self::drain();
            }
            return $status;
        }

        /**
         * The head of a classic answer: the status and headers that the
         * code set, with PHP's default content type.
         *
         * @return array{0: int, 1: array<string, list<string>>}
         */
        public static function head(): array
        {
            $headers = self::headers();
            if (!isset(array_change_key_case($headers)['content-type'])) {
                $headers['Content-Type'] = ['text/html; charset=UTF-8'];
            }
            return [http_response_code() ?: 200, $headers];
        }

        /**
         * The headers of an answer that the code returned, with those that it
         * set beside it: a cookie of setcookie() or of a session is one
         * more, and any other counts where the answer does not name it. With
         * $guessed the names are Cairo's, for a string or an array that was
         * returned, and the code's own come first.
         *
         * @param array<string, string|list<string>> $headers
         * @return array<string, string|list<string>>
         */
        public static function beside(array $headers, bool $guessed = false): array
        {
            $names = [];   // in small letters => as the answer has them
            foreach ($headers as $name => $value) {
                $names[strtolower((string) $name)] = $name;
            }
            foreach (self::headers() as $name => $values) {
                $lower = strtolower((string) $name);
                $own = $names[$lower] ?? null;
                if ($lower === 'content-length') {
                    continue;   // of what the code would have written
                }
                if ($own === null) {
                    $headers[$name] = $values;
                } elseif ($guessed) {
                    $headers[$own] = $values;
                } elseif ($lower === 'set-cookie') {
                    $headers[$own] = array_values(array_unique([...array_values((array) $headers[$own]), ...$values]));
                }
            }
            return $headers;
        }

        /** @return array<string, list<string>> the headers set with header() */
        private static function headers(): array
        {
            \cairo_call_header_callback();   // it can set one more
            $out = [];
            foreach (headers_list() as $line) {
                [$name, $value] = array_pad(explode(':', $line, 2), 2, '');
                $out[trim($name)][] = ltrim($value);
            }
            return $out;
        }
    }
}
