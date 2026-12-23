# The admin API

New in 0.18. A running server answers the admin API on a Unix socket: what it
runs, its PHP threads, its log, and a reload, a drain or a stop. The
[cairo CLI](cairo-cli.md) uses it for `cairo status`, `reload`, `drain`,
`stop` and `logs`, and so can a script or a dashboard that runs as the same
user.

```sh
cairo admin info        # the version, PHP, pid, entry file, mode and servers
cairo admin stats       # threads, threads running PHP, requests in flight, restarts, recycled threads, reloads
cairo admin config      # cairo.yml, the php.ini PHP was started with, the flags given
cairo admin reload      # new code, as the reload signal
cairo admin drain       # /readyz answers 503; the server goes on serving
cairo admin stop        # stops, as SIGTERM, with the drain of cairo.yml
cairo admin logs -f     # the last 1,000 log lines, then the new ones
```

`cairo admin` is the runtime's own command, which finds the socket of the
app in the current directory; `--socket PATH` names another. It speaks
only to a socket of your user's in a directory that you alone may use, the
same rule the server follows, so a socket that another user made in a
shared directory is refused. `cairo admin logs` writes control characters
as text (`\x1b`) when its output is a terminal. In a container,
run it in there: `docker exec my-app cairo admin stats`.

## Where it listens

A server with a [cairo.yml](configuration.md) listens on a socket of its
own, at a place that is known from the app's directory: a hash of the
directory, under `$XDG_RUNTIME_DIR/cairo`, or `cairo-UID` in the system's
temporary directory. `admin.socket` in the file names another path
(relative to the file), or turns it off with `false` (`off`, `no` and `0`
too, in any case); `cairo admin` looks
where the file says. A server without a cairo.yml has no socket unless
`cairo serve --admin-socket auto` (or a path) asks for one, and
`--admin-socket off` turns it off for any.

The socket is the only way in: the API is never on a server's port. Its
directory is made for the server's user alone (0700), and a directory that
anyone else may use is refused, with a warning, also one that a path of the
file names: put such a socket in a directory of its own (`run/admin.sock`),
not in the app's. The socket is 0600, so the file
system's permissions are the API's authentication: whoever can use the
socket is the server's user. A server that finds a socket that answers
leaves it alone and serves without one, with a warning; one that does not
answer is replaced. A path that names a file that is no socket is refused,
and the file is left alone.

## The API

Version 1, HTTP on the socket. It only grows: a field or an endpoint may be
added, and none is taken away or changes its meaning.

| Request | Answer |
|---|---|
| `GET /v1/info` | `version`, `php`, `pid`, `started`, `dir`, `config`, `entry`, `mode`, `servers` (`kind`, `listen`) |
| `GET /v1/stats` | `threads`, `busy`, `offload_threads`, `in_flight`, `restarts`, `recycled`, `reloads` |
| `GET /v1/config` | `file`, `php_ini`, `no_ini`, `ini`, `flags` |
| `GET /v1/logs` | The last 1,000 log lines; `?follow=1` goes on with the new ones. A follower that falls 256 lines behind is dropped |
| `POST /v1/reload` | `{"done": true}`, or `{"done": false, "error": "..."}` when the new code did not load |
| `POST /v1/drain` | `{"done": true}` |
| `POST /v1/stop` | `{"done": true}`, and the server stops |

```sh
curl --unix-socket "$XDG_RUNTIME_DIR/cairo/<hash>.sock" http://cairo/v1/stats
```

Go code reaches it with the package `github.com/cairophp/cairo/admin`:
`admin.Dial(admin.Socket(dir))`, then `Info`, `Stats`, `Config`, `Reload`,
`Drain`, `Stop` and `Logs`.
