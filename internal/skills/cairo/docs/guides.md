# Guides

Hands-on tutorials: each one builds a small service from an empty folder,
step by step, and every command and every line of code in it was run on
Cairo 0.11, or on the version the guide names at its top. Pick the one closest to what you want to build. The
[Reference](overview.md) has the details of every feature they use.

## Start here

- [Your first app: a JSON API in ten minutes](first-app.md): install Cairo,
  declare routes in `server.php`, and see one PHP thread serve 50 waiting
  requests at once.
- [Which mode does my app need?](choose-a-mode.md): fibers, isolated or
  classic, in four questions.

## Build services

- [A REST API on PostgreSQL](rest-api.md): a connection pool, deadlines, and
  a 503 instead of a pile-up.
- [A gRPC service and its client](grpc-service.md): a `.proto` file, the
  generated classes, streams, and an HTTP front for it.
- [Call several services at once](parallel-calls.md): `async()`, `all()`
  and a deadline for the whole page.
- [Move CPU work off the request](offload-work.md): image thumbnails on the
  offload threads.
- [Stream an export and push live updates](live-updates.md): a CSV of a
  million rows, Server-Sent Events and topics.
- [A chat room with WebSockets](chat-room.md): rooms, broadcasts and limits.
- [Private notifications with the Mercure hub](mercure-notifications.md):
  the hub in the binary, with signed subscriptions.
- [Commands and queue workers](workers.md): `cairo php`, and a worker that
  runs four jobs at once and stops cleanly.
- [Go and PHP in one app](go-and-php.md): an uptime monitor on
  PostgreSQL, where Go checks the sites on its own schedule and PHP keeps
  the data; PHP calls Go and Go calls PHP.
- [Rust and PHP in one app](rust-and-php.md): the same uptime monitor with
  its checks written in Rust; PHP calls Rust and Rust calls PHP.

## Run your framework

- [A Laravel app on Cairo, through Octane](laravel.md)
- [A Symfony app on Cairo](symfony.md)
- [WordPress and other PHP scripts](wordpress.md)

## Production

- [Ship it: Docker, HTTPS and limits](production.md)
- [Watch it: metrics, slow requests and traces](observe.md)
- [Keep a C extension from blocking](c-extensions.md)
