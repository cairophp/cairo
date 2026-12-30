# gRPC

`cairo gen` turns `.proto` files into PHP: a class per message (typed
properties, a named-argument constructor, `fromArray()` / `toArray()`), a class
of constants per enum, and per service an interface to implement, a typed
client and the compiled `.proto` file that both use. It needs no `protoc` and
no `google/protobuf` runtime.

```sh
cairo gen --out gen proto/helloworld.proto     # -I DIR for imports
```

```php
require __DIR__ . '/gen/autoload.php';

final class Greeter implements Helloworld\GreeterInterface
{
    public function SayHello(HelloRequest $request, Cairo\Context $ctx): HelloReply
    {
        if ($request->name === '') {
            throw new Cairo\Grpc\Exception(Cairo\Grpc\Code::INVALID_ARGUMENT, 'name is required');
        }
        return new HelloReply(message: "Hello {$request->name}");
    }
}

$grpc = new Grpc\Server(':9000');
$grpc->service(Greeter::class);
```

### Register a service

A [program](programs.md) (`cairo run`) makes the server itself, with
`new Cairo\Grpc\Server(':9000')`, which has the same methods.

The class is all that `service()` needs (from 0.21): the interface it
implements names the service, and the generated code has the compiled `.proto`
file. The server needs no `.proto` file at run time.

| You write | When |
|---|---|
| `->service(Greeter::class)` | The class has no constructor arguments. Each PHP thread makes one object of it. |
| `->service(new Orders($pool))` | You make the object yourself. |
| `->service(OrdersInterface::class, Shop::class)` | `Shop` implements the interfaces of two services: register it once for each. |
| `->proto('orders.proto')->service('orders.Orders', Orders::class)` | The handler has no generated interface and works with arrays. The only form up to 0.20.0. |

A mistake stops the server at its start, with an error that says what to
write: a class that does not exist or implements no generated interface, a
constructor with arguments, or a service that is registered twice. When you
come from 0.20.0 or older, run `cairo gen` again first: the interfaces that
it wrote do not name their service yet. Until then the last form goes on
working with them.

A change of the `.proto` file changes what the server declares, so after
`cairo gen` start the server again ([`--watch`](reload.md) does it for you).

### How a message crosses

Go reads each call with the method's descriptor and passes it to PHP as an
array in protojson's shape; when a handler's first parameter is a generated
class, Cairo builds it with `fromArray()`, and a returned object goes back
through `toArray()`. Handlers that take and return plain arrays keep working.

A handler ends its call with a status by throwing a `Cairo\Grpc\Exception`:
its code and its text go to the client. Any other exception ends the call
with INTERNAL and the text `internal error`, and is written to the log. A
code that is none of gRPC's (0, or above 16) is sent as UNKNOWN.

The array is written straight from the message's bytes, and a reply is read
back into bytes the same way: no message object and no JSON text in between.
A message that holds a `google.protobuf` well-known type, a message of a
proto2 file, and a value in one of the looser forms that protojson reads (a
number given as a string for a 32-bit field, say) take the longer way through
protojson itself. The result is the same either way; only the cost differs,
about 0.15 µs against 2.5 µs for a small message. A reply that is no message
of the method's type (a field of the wrong type, or a field the message
does not have) ends its call with INTERNAL; the log says what was wrong
with it, and the client only learns the message's type.

A message's array has every field of every message in it, set or not, so it
is larger than the message's bytes: a list of a thousand empty messages is
a few kB of bytes and a thousand arrays. gRPC receives messages of 4 MiB at
most, and Cairo gives a PHP thread only those whose array takes about
32 MiB of memory at most and whose JSON form nests at most 512 levels deep,
which is what PHP decodes. A larger or deeper one ends its call with
RESOURCE_EXHAUSTED before PHP sees it, and so does such a reply to a call
that PHP made with `Cairo\Grpc\Client`: the call throws a
`Cairo\Grpc\ClientException` with that code.

Mapping: properties use the protojson (lowerCamelCase) field names; 64-bit
integers are PHP `int`; `bytes` are raw strings; enums are `int` with
constants; `optional` and `oneof` fields are nullable; nested types are
`Outer_Inner`; `google.protobuf.*` well-known types stay in their protojson
form (a string for `Timestamp`). A field whose `json_name` PHP cannot have
as a property's name (`"user-id"`) keeps that name as its key in the array,
and its property has the field's own name (`$user_id`). `cairo gen` refuses
an `option php_namespace` that is no PHP namespace, in the file and in the
files it imports: the namespace is written into the classes and is their
directory under `--out`.

From 0.21:

- An enum with `allow_alias` takes every name of a number, and `name()`
  gives the first.
- A `double` or `float` that is `NAN` or `INF` crosses both ways, in arrays
  and in the generated classes.
- A field named `this` is the property `$PBthis`: PHP has no `$this` there.
- PHP does not tell the case of a class's or a method's name. `cairo gen`
  refuses two messages that would be one class to PHP (`URL` and `Url`), and
  two methods of a service that would be one, with both names in the error.
  When a message has the name of a service's client or interface
  (`OrderClient` beside the service `Order`), the message keeps it and the
  service's class is `PBOrderClient`.

### Methods with `google.protobuf` messages

The request or the reply of a method may be a `google.protobuf` type itself.
It is then what protojson has for that type, in a handler, in a stream and in
the client (from 0.21; the generated methods said `array` for all of them
before):

| Type | In PHP |
|---|---|
| `Struct`, `ListValue`, `Any`, `Empty` | an array |
| `Timestamp`, `Duration`, `FieldMask` | a string (`"2026-12-28T10:00:00Z"`, `"90s"`, `"a,b"`) |
| `StringValue`, `BoolValue`, `DoubleValue` and the other wrappers | the value itself (a string for the 64-bit integers, base64 for `BytesValue`) |
| `Value` | any value |

```php
// rpc Rename (google.protobuf.StringValue) returns (google.protobuf.Timestamp);
public function Rename(mixed $request, Context $ctx): mixed
{
    return gmdate('Y-m-d\TH:i:s\Z');   // $request is the string
}
```

`null` and `[]` as a reply are the message with nothing set. In a stream of
`Value`, `recv()` returns `null` at the end and for a null that was sent, so
send such values in a message of your own.

### Several `.proto` files

Services of several `.proto` files are registered one after another on one
server. Without generated classes, `$grpc->proto()` can be called for each
file, and `protos` of a client is a list. Each file is read from its own
directory, so two of them may have one name (`eu/shop.proto` and
`us/shop.proto`; from 0.21), and the same file may come twice, also as another
one's import. A type that two files define in two ways stops the server at its
start, and fails the client's calls, with the type's name.

Streaming methods get a `Cairo\Grpc\ServerStream`. Server streaming handlers
take `(request, stream, ctx)` and `send()` their replies; client-streaming
and bidirectional ones take `(stream, ctx)` and `recv()` (or `foreach`) the
client's messages until `null`. A client-streaming handler returns its reply,
and an exception ends the stream with its status:

```php
public function CountUp(CountRequest $request, ServerStream $stream, Cairo\Context $ctx): void
{
    for ($i = 1; $i <= $request->count; $i++) {
        $stream->send(new HelloReply(message: "{$request->name} $i"));
    }
}

public function Chat(ServerStream $stream, Cairo\Context $ctx): void
{
    foreach ($stream as $request) {           // HelloRequest objects
        $stream->send(new HelloReply(message: "Hello {$request->name}"));
    }
}
```

`send()` queues the reply for Go to write with one call and returns without
a fiber switch; once 64 replies are waiting, it waits for room. Queued replies reach
the client before the call's status, and a write that failed (the client went
away) is thrown by the next `send()`.

Go reads the client's messages ahead of the handler, from its first `recv()`:
64 messages or 1 MiB at most, after which the client meets HTTP/2's flow
control as it does with any reader that is slow. `recv()` waits only when
none has arrived, so a handler that reads many messages does not pay a wait
for each.

**Illustration: A gRPC stream: read ahead, sent from a queue.** On the site this is animated; these are its code and its steps.

`Greeter.php`:

```php
public function Chat(
    ServerStream $stream,
    Context $ctx,
): void {
    foreach ($stream as $request) {  // HelloRequest
        $stream->send(new HelloReply(
            message: "Hi {$request->name}"));
    }
}
```

1. The client opens the stream. The handler's `foreach` asks for a message, and none has come, so its fiber waits.
2. The client sends three messages. Go reads them ahead of the handler.
3. The handler takes all that has arrived. `recv()` waits only when nothing has, so a burst of messages does not cost a wait each.
4. `send()` puts the reply in Go's queue with one call and returns, without a fiber switch.
5. The other two follow, and one goroutine writes the queue to the client. Once 64 replies wait, `send()` waits for room: a slow client holds back only this handler.
6. All three replies are out, and the handler waits for the next message like any other wait.

Health checking (`grpc.health.v1`) is built in. Server reflection, which
tools such as grpcurl and Postman ask a server what it serves, is yours to
turn on:

```php
$grpc = new Grpc\Server(':9000');
$grpc->proto(__DIR__ . '/proto/app.proto')->reflection();
```

`grpcurl -plaintext localhost:9000 list` works then. Reflection describes
every service and message of the app to whoever reaches the port, so leave
it off where the port is public and the API is not.

Two limits hold for every server:

- **A reply has 60 seconds to be written.** A client of a stream that takes
  no replies is given up after that long: the handler's `send()` throws and
  the call ends with `CANCELLED`. A client that reads, however slowly,
  stays.
- **One connection has 250 calls open at most.** A client with more waits
  with the next one until one ends, which its gRPC library does by itself.

To serve gRPC over TLS, give the server a certificate:
`$grpc->tls($certFile, $keyFile)`. The two PEM files are read again when they
change; see [HTTPS and HTTP/2](https.md).

Calling gRPC services: the generated client carries its `.proto` descriptors,
and `Cairo\Grpc\Client` takes arrays with `.proto` files. Calls run through
grpc-go on a goroutine in Go (only the fiber waits, and the request's
deadline caps the call); connections are shared across requests and threads.

```php
$greeter = new Helloworld\GreeterClient('greeter:9000', ['timeout' => 2]);   // tls => true or [cafile, cert, key, server_name]
$reply = $greeter->SayHello(new HelloRequest(name: 'Cairo'), ['metadata' => ['x-trace' => $id]]);

$client = new Cairo\Grpc\Client('greeter:9000', ['protos' => [__DIR__ . '/proto/helloworld.proto']]);
$reply = $client->call('/helloworld.Greeter/SayHello', ['name' => 'Cairo']);       // a protojson array
$full = $client->invoke('/helloworld.Greeter/SayHello', ['name' => 'Cairo']);      // ->message, ->headers, ->trailers
```

The files that a client names are read as PHP code reads a file (from
0.21): a relative name from the directory that the code is in when it
makes the client, and the files of `protos`, `cert` and `key` from inside
`open_basedir` alone (a `cafile` is not held to it, and what a `.proto` file
imports is read from that file's directory). For a file outside it each call
of the client throws, with INTERNAL for a `.proto` file and UNAVAILABLE for a
certificate or a key.

A client's connection is kept for the life of the server, and it connects
again whenever the other side ended the connection. The files of `cafile`,
`cert` and `key` are read for each of those handshakes (from 0.21), so a
certificate that was renewed needs no restart. A server keeps at most 1,024
such connections, one for each target and its TLS options: at that number a
new target takes the place of the connections that have had no call for half
an hour, and its calls throw with UNAVAILABLE when there is none.

A status other than OK throws `Cairo\Grpc\ClientException` with the status
code, and so does a call that could not be made. It is a
`Cairo\Grpc\Exception`, so code that catches that catches it. But it is the
other server's status, not one for the caller of a gRPC handler that made
the call: its text is the other server's, or names it (the address that
could not be reached). Left uncaught in a handler it ends the call being
served with INTERNAL and goes to the log, like any exception that is not a
status. A handler that is a gateway chooses what its caller learns:

```php
try {
    return $this->backend->SayHello($request);
} catch (Cairo\Grpc\ClientException $e) {
    if ($e->getCode() === Cairo\Grpc\Code::NOT_FOUND) {
        throw new Cairo\Grpc\Exception(Cairo\Grpc\Code::NOT_FOUND, "nobody is called {$request->name}");
    }
    throw $e;   // INTERNAL for the caller, the backend's words for the log
}
```

`examples/gateway` is such a server, to run.

Streaming methods return a `Cairo\Grpc\ClientStream`, whose `send()` and
`recv()` throw the same exception:

```php
foreach ($greeter->CountUp(new CountRequest(name: 'n', count: 3)) as $reply) { ... }   // server streaming

$join = $greeter->JoinNames();                     // client streaming
$join->send(new HelloRequest(name: 'Ada'));
$reply = $join->closeAndRecv();

$chat = $greeter->Chat();                           // bidirectional
$chat->send(new HelloRequest(name: 'one'));
$reply = $chat->recv();                             // null once the server is done
$chat->closeSend();
```

`Cairo\Grpc\Client` has the same through `stream()` and `serverStream()`.
A stream keeps the request's deadline, and `close()` (or dropping the
object) cancels it.

A client's stream works like a handler's. `send()` queues the request for Go
to write and returns; once 64 are waiting, it waits for room. A request that
is no message of the method's type is refused by its own `send()`; one that
could not be written is thrown by the next `send()` or by `closeSend()`,
which returns once all that was sent is written. The status of the call
comes from `recv()`, after the replies that arrived before it. Replies are
read ahead in Go, 64 or 1 MiB at most, and `recv()` waits only when none has
arrived.

Messages cross between the client and PHP as they do in the server: straight
between protobuf's bytes and PHP's array, with protojson for the same
exceptions.
