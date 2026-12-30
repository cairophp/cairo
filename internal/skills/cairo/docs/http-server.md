# HTTP server limits

Go's HTTP server serves every connection, so its limits are what stand
between a client and the PHP threads. They are set on the server you
declare, or on the `new Cairo\Http\Server(':8080')` of a
[program](programs.md), which has the same methods:

```php
$http = new Http\Server(':8080');
$http->timeouts(read: 30, write: 30, header: 10, idle: 120);
```

| Argument | Default | What it bounds |
|----------|---------|----------------|
| `read` | 0 (none) | Reading a whole request, its head and body |
| `write` | 0 (see below) | Writing an answer; for a [streamed answer](streaming.md) or a [WebSocket](websockets.md), each piece that is written |
| `header` | 10 | Reading a request's head: a client that has not sent its headers within this many seconds is cut |
| `idle` | 120 | How long a kept-alive connection may wait for its next request before it is closed |

All are in seconds, and 0 turns the limit off. A negative value is refused
when `server.php` runs.

`header` and `idle` are on by default so that a server reached straight from
the internet is safe without a proxy in front: without them, a client that
sends its head one byte at a time, or that opens connections and leaves
them, keeps them open for as long as it likes (slowloris). A connection that
is streaming an answer and a WebSocket are not idle, and neither limit ends
them.

Without a `write` timeout no answer has a time for the whole of it, so a
large download to a slow client is not cut. A client that stops reading is
still dropped: each write to it has 60 seconds, a piece of a streamed
answer, a WebSocket's message, or 64 KiB of a large answer. What it would
hold otherwise is the answer's memory and, where it streams in isolated or
classic mode, a PHP thread. With a `write` timeout that time bounds a whole
answer and each write of a stream.

gRPC servers close a connection that has had no call for 2 minutes, with a
GOAWAY that a client answers by connecting again on its next call.

## The request's path

A client may encode any character of a path (`%2F` for a slash, `%0A` for a
line break), and Go decodes the path before it looks for a route. What your
code gets of it:

| What | Its form | Example for `GET /files/a%20b%2Etxt?x=1` |
|------|----------|------------------------------------------|
| `$req->path()`, `$_SERVER['PATH_INFO']` | decoded | `/files/a b.txt` |
| `$req->param('name')` | decoded | `a b.txt` |
| `$_SERVER['REQUEST_URI']`, and the URI of a Symfony, Laravel or PSR-7 request | as the client wrote it, with the query | `/files/a%20b%2Etxt?x=1` |

`REQUEST_URI` is what PHP-FPM, Apache and nginx give PHP too: an app prints
it into a page or a redirect, where the client's own encoding of `"` and `<`
keeps it harmless, and a framework decodes it once itself. Compare and
route on the decoded forms.

Three kinds of path never reach your code:

- **A control character** (`%00`, `%0D%0A`, anything below a space):
  400. No route or file has one, and decoded into a log line or a header
  it would start another.
- **A slash inside a one-part parameter.** `/files/..%2Fsecret` does not
  match `/files/{name}`: a parameter of one part holds one part, as in
  Symfony's and Laravel's routers. The answer is 404. A parameter that is
  meant to hold a path is declared as the rest of it, `/files/{name...}`.
- **A part that is `.` or `..` in any parameter** (`%2E%2E`, `..%2F`):
  404. Written plainly (`/files/../x`), Go's router redirects such a path
  to its clean form first.

So a parameter of one part can be joined to a directory and stays inside
it:

```php
$http->get('/files/{name}', function (Request $req): Response {
    $file = __DIR__ . '/files/' . $req->param('name');   // one file name, never ../
    return is_file($file) ? Response::text(file_get_contents($file)) : Response::text('not found', 404);
});
```

A `{name...}` parameter holds slashes by design: check what it names
(`realpath()` against the directory) before opening it, or serve the
directory with [`static()`](frameworks.md), which does.

## Request bodies, forms and uploads

Go reads a request's body and parses its form before PHP runs, and it does
so within the limits your `php.ini` sets, as PHP-FPM does:

| `php.ini` setting | PHP's default | What it bounds |
|-------------------|---------------|----------------|
| `post_max_size` | 8M | A request's body. More gets 413, before any of it is read when `Content-Length` says so. 0 is no limit |
| `upload_max_filesize` | 2M | One uploaded file. A larger one arrives with `UPLOAD_ERR_INI_SIZE` and no content |
| `max_file_uploads` | 20 | Files in one request; those past it are left out. A field that no file was chosen for is not counted |
| `file_uploads` | On | Off leaves every file out |
| `max_input_vars` | 1000 | Fields of a form; those past it are left out |
| `max_multipart_body_parts` | -1 | Parts of a multipart body (-1 is `max_input_vars` + `max_file_uploads`); more gets 400 |
| `upload_tmp_dir` | the system's | Where uploads are written |

The settings are read once, when the server starts. To accept larger
uploads, raise `post_max_size` and `upload_max_filesize`, as for any PHP
server. [`Middleware::maxBody()`](middleware.md) lowers the limit of a body
for one server. A form's own `MAX_FILE_SIZE` field works as in PHP: a file
after it that is larger arrives with `UPLOAD_ERR_FORM_SIZE`. It is the
client's, so check a file's size yourself.

Three more limits are Cairo's own:

```php
$http->maxBodies(512 << 20);   // bytes of request bodies in memory at once
```

- **Bodies in memory.** A server keeps at most `maxBodies()` bytes of
  request bodies at a time, 256 MiB by default: a body counts from its first
  byte until PHP has answered its request, and an uploaded file until it is
  removed. A request that arrives when the budget is used up gets 503 with
  `Retry-After: 1`. The limit keeps many clients that send large bodies at
  once from taking the machine's memory; set it to what the machine has for
  them.
- **Time for a body.** Once its head has arrived, a request has 60 seconds
  to send its body (or the `read` timeout, when that is set and shorter). A
  route with [`streamBody()`](streaming.md) has no such limit.
- **Uploaded files.** Uploads are written to a directory of the server's own
  inside `upload_tmp_dir`, which only the server's user can read, and removed
  when their request is answered. `is_uploaded_file()` and
  `move_uploaded_file()` accept a file only during the request that uploaded
  it. Under an `open_basedir`, `move_uploaded_file()` and `$file->moveTo()`
  check the place the file goes to and not the upload, as PHP's own function
  does, so the setting need not list `upload_tmp_dir` (from 0.21).
  `$file->contents()` reads the upload under the setting: move it first, or
  keep the uploads in a folder that the setting lists.

Field names follow PHP's rules: `a[b][]` builds arrays in `$_POST`,
`$_FILES`, `$req->form()` and the PSR-7 request exactly as `parse_str()`
does, and `$_POST` is filled for POST requests only.

## Request headers and cookies

PHP has a request's header as `$_SERVER['HTTP_...']`, its name in capitals
and with every character that is no letter or digit turned into `_`. So a
header named `X_Forwarded_For` or `X.Forwarded.For` would be the same
variable as `X-Forwarded-For`, and a client could put its own value where a
proxy's is. Cairo therefore hands PHP only the headers whose names are
letters, digits and `-`, in every mode and to every kind of request
(`$req->header()`, `$_SERVER`, the Symfony, Laravel and PSR-7 requests).
nginx and Apache do the same before PHP-FPM. Two more never reach PHP:

- **`Proxy`**. It would be `HTTP_PROXY`, the variable that much code takes
  for the proxy of its own outgoing requests.
- **The `Host` field.** The host of a request is one value, whether it came
  in HTTP/1's `Host` or HTTP/2's `:authority`: `HTTP_HOST` and
  `SERVER_NAME` have it (isolated and classic mode, and the Symfony,
  Laravel and PSR-7 requests). `$req->header('Host')` is `null`, and up to
  0.20 `Cairo\Http\Request` has no method that gives the host.

A client or a proxy of your own that sends a header with `_` in its name has
to send it with `-`.

Cookies are read by PHP's own rules wherever your code gets them (`$_COOKIE`
in isolated and classic mode, the cookies of a Symfony, Laravel or PSR-7
request): a name is not URL-decoded, `.` and spaces in it become `_`
(`a.b` is `$_COOKIE['a_b']`), `a[b]` builds an array, the first of two
cookies with one name is kept, and no more than `max_input_vars` are read.
A value is decoded as PHP decodes it: `%20` is a space and `+` stays `+`.
