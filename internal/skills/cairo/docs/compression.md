# Compression

`$http->compress()` has Go compress what the server answers, for the clients
that accept it:

```php
$http = $app->http(':8080');
$http->compress();
```

Nothing is compressed unless the server declares it. PHP does nothing for
it: a handler returns its answer as before, and its thread is on to the next
request while Go compresses.

## What a client gets

A client says what it accepts in `Accept-Encoding`, and Cairo answers with
one of three encodings:

| Encoding | `Content-Encoding` | Used for |
|---|---|---|
| Zstandard | `zstd` | an answer made for one request, when the client accepts it (current Chrome, Edge, Firefox and Safari do) |
| gzip | `gzip` | an answer made for one request, for every other client |
| Brotli | `br` | an answer that Go keeps: a route with [`cache()`](response-cache.md) |

Brotli makes the smallest answer and costs several times the CPU of the
other two, so by default it is used where an answer is compressed once and
sent many times. The client's own weights (`gzip;q=1.0, zstd;q=0.5`) come
first; between encodings it weighs the same, the server's order decides.

It covers everything the server answers:

- **The routes.** An answer that a handler returns whole is compressed in
  one piece and sent with its new `Content-Length`, up to 4 MiB; a larger
  one is compressed as it is written.
- **Files**: those of `static()` and `publicDir()`, and the file an answer
  names for [`sendfile()`](streaming.md#files-that-go-sends).
- **Streams.** A [streamed answer](streaming.md) is compressed piece by
  piece: the client can read every `write()` when it is made.
- **Classic mode.** What a script echoes, with or without a declaration
  (`cairo serve <folder> --compress`).

A cached route is compressed once for each encoding its clients ask for,
and the compressed bodies are kept with the entry and count against the
cache's 64 MiB.
An answer of such a route that the cache does not keep (one that sets a
cookie, a `private` one, one of more than 1 MiB) is compressed for its
request, as the answer of any route is.

## What leaves as it is

- A body shorter than `minBytes` (1024): it fits one packet already, and
  compressing costs CPU whatever the size.
- A body whose `Content-Type` is not text-like: an image, a video, an
  archive, a PDF. They are compressed already.
- **Server-Sent Events** (`text/event-stream`), from `Response::events()`,
  `Response::eventsFrom()` and the Mercure hub. Such an answer stays open
  for hours, and an open encoder holds memory for each client (below).
- A request with `Range`, and an answer that is a part of a body (206): the
  ranges are those of the bytes as they are.
- An answer that has a `Content-Encoding` of its own, or
  `Cache-Control: no-transform`.
- A WebSocket.

Every answer that could have been compressed has `Vary: Accept-Encoding`,
compressed or not, so a cache in front keeps the encodings apart.

## Settings

```php
$http->compress(
    encodings: ['zstd', 'br', 'gzip'],   // Brotli for every answer too
    minBytes: 2048,
    types: ['text/*', 'application/json', 'application/*+json'],
    levels: ['zstd' => 3, 'br' => 4, 'gzip' => 6],
);
```

| Argument | Default | Meaning |
|---|---|---|
| `encodings` | `zstd`, `gzip`, and `br` for cached routes | what an answer made for one request may be encoded with, in the server's order of preference. A list is used as it is: with `br` in it, every answer may be Brotli |
| `minBytes` | 1024 | a shorter body is not compressed |
| `types` | the text-like types: `text/*`, JSON, JavaScript, XML, SVG, fonts, WebAssembly | the media types to compress, with one `*` for any run of characters. A list replaces the default |
| `levels` | `zstd` 1, `br` 5, `gzip` 1 | by encoding: zstd 1 to 22, Brotli 0 to 11, gzip 1 to 9 |
| `skipPrivate` | `false` | `true`: a signed-in client's private answers leave uncompressed ([BREACH](#secrets-in-compressed-pages-breach)) |

The default levels are the fastest of zstd and of gzip. A higher level buys
a few percent of size for much more CPU at every request (see the numbers
below), which is the wrong trade for an answer that is compressed once and
thrown away. Where an answer is kept, Brotli does the work once.

## ETags

A strong `ETag` names the bytes of a body, and a compressed body is other
bytes. So Cairo adds the encoding's name to a strong ETag on the way out
(`"abc"` becomes `"abc-zstd"`), and takes it off `If-None-Match` and
`If-Match` on the way in. Your handler compares with the ETag it made, and a
client that comes back with the one it was given still gets its 304. A weak
ETag (`W/"abc"`) is left alone.

## Secrets in compressed pages (BREACH)

The size of a compressed answer depends on how much of it repeats. A page
that holds a secret (a CSRF token) next to text that its client chose (a
search term that is echoed back) can leak the secret to someone who can make
the browser send many requests and watch the sizes: the answer gets a little
shorter when the guess matches. This is the BREACH attack, and it is about
compression over HTTPS in general, whatever the server.

Compression is off unless you declare it. When it is on, send such a page
with `Cache-Control: no-transform`, and Cairo leaves it as it is:

```php
return new Response(200, [
    'Content-Type' => 'text/html; charset=utf-8',
    'Cache-Control' => 'private, no-transform',
], $page);
```

Where you cannot mark every such page, `skipPrivate` does it for the
signed-in ones at once: an answer with `Cache-Control: private` or
`no-store`, to a request that has a cookie or an `Authorization` header,
leaves uncompressed. That is what a framework sends with a page that belongs
to a session (Laravel and Symfony mark such an answer `private`, or
`no-cache, private`), and the public pages, which hold no secret of a
client's, are compressed as before:

```php
$http->compress(skipPrivate: true);
```

```yaml
http:
  - listen: ":8080"
    compress:
      skip_private: true
```

It is off by default, because it costs bytes: a signed-in user's pages leave
at their full size. Turn it on for an app whose session pages echo what a
client sent next to a secret, unless you mark those pages yourself.

Symfony masks its CSRF token differently on every answer, so that token is
safe as it is. Laravel's is the same for a whole session.

Cairo never decompresses a request's body: a body that a client sent
compressed reaches PHP as it came.

## What it costs

Compression trades CPU for bytes. Measured on one machine with the server
on 2 CPUs (4 PHP threads, fibers, 64 connections that send a browser's
headers, MariaDB on the same machine), at the default levels:

| Request | Encoding | Bytes sent per answer | CPU per request | Requests/s at full load |
|---|---|---:|---:|---:|
| An API request: two MySQL queries, 1.1 KB of JSON | none | 1,363 | 120 µs | 14,235 |
| | zstd | 633 | 142 µs | 11,974 |
| | gzip | 671 | 150 µs | 11,415 |
| A rendered list page: one query of 60 rows, 24 KB of HTML | none | 24,835 | 228 µs | 7,961 |
| | zstd | 3,189 | 312 µs | 5,771 |
| | gzip | 3,709 | 298 µs | 6,011 |
| | Brotli at every request (`encodings` with `br`) | 2,793 | 968 µs | 2,050 |
| The same page from the [response cache](response-cache.md) | none | 24,759 | 37 µs | 53,775 |
| | Brotli, kept | 2,797 | 30 µs | 65,295 |
| | gzip, kept | 3,706 | 30 µs | 66,299 |

- **A page is 87% smaller for about 80 µs of CPU.** On a server that is at
  full load and whose clients are next to it, that CPU is requests it does
  not answer. Over a real network the bytes are what a client waits for,
  and what you pay for.
- **A short answer gains little.** The API answer costs 22 to 30 µs to
  save 700 bytes that fit one packet either way. Raise `minBytes` for an API
  of short answers, or leave compression to the routes that render pages.
- **A cached page gets faster**, by a fifth: it was compressed once, and
  there are fewer bytes to write at every request.
- **With compression declared and a client that accepts none**, a request
  costs what it did (122 µs against 120, within the noise). Without the
  declaration nothing runs at all.
- **Higher levels cost more than they save here.** On the list page, zstd 3
  and gzip 5 made the answer 4% and 5% smaller than zstd 1 and gzip 1, for
  1.6 and 1.9 times the CPU of compressing it. An encoder's tables are cold
  when PHP has just run, and the larger tables of a higher level take longer
  to come back to.

A loop that compresses one body again and again measures less than half of
this: there the tables stay warm. Measure with requests whose answers
differ.

## Memory of streams

An answer that is returned whole borrows an encoder for the microseconds it
takes and gives it back, so it holds no memory while its client reads. A
stream holds an open encoder for as long as it lasts:

| Encoding | An open encoder, once 500 KB went through it |
|---|---:|
| zstd | 1.7 MB |
| gzip | 0.8 MB |
| Brotli (when `encodings` has `br`) | 2.0 MB |

A stream that has sent little holds less: 1,000 open streams that had sent
one line each took 64 KB a stream as they were, 119 KB with zstd and 95 KB
with gzip.

That is why Server-Sent Events are never compressed. For a long stream of
another type that should not pay it, send `Cache-Control: no-transform`
with it. And a server holds at most 128 open encoders: while that many
answers go through one, the next leaves uncompressed, so many slow clients
of a stream cost a server no more than that.

A file that leaves compressed holds an encoder too, until it has left, and
so does an answer of more than 4 MiB.

## Clients that stop reading

Compression changes nothing about [the time a write
has](http-server.md): a client that stops reading is dropped after the
server's write timeout, or after 60 seconds on a server with none, whether
its answer is compressed or not. That holds for an answer, a cached
answer, each piece of a stream, and a file that leaves compressed, so no
client holds an encoder for longer than it reads.
