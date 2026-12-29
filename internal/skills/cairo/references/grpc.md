# gRPC

Cairo reads `.proto` files itself: no `protoc`, no `grpc` PHP extension, no
`google/protobuf` package. Go serves the calls (grpc-go); PHP implements the
methods.

## Generate classes

```sh
cairo gen --out gen proto/inventory.proto        # -I DIR for imports; repeatable
```

Writes, under the proto package's namespace (or `option php_namespace`):
a class per message (typed properties, named-argument constructor,
`fromArray()`, `toArray()`), a class of constants per enum, and per
service an `XxxInterface`, a typed `XxxClient` and an `XxxProto` (the
compiled `.proto` file, which the other two use). `require
'gen/autoload.php'`. Re-run after every `.proto` change.

Mapping: properties use protojson lowerCamelCase (`price_cents` →
`$priceCents`); int64 is PHP `int` (a string in JSON output); `bytes` are
raw strings; enums are `int` constants; `optional`/`oneof` fields are
nullable; nested types are `Outer_Inner`; well-known types stay in protojson
form (`Timestamp` is a string). A method whose request or reply is itself a
`google.protobuf` type has that value: `array` for `Struct`, `ListValue`,
`Any` and `Empty`, `mixed` for the others (a string for a `StringValue`).
Two messages whose names differ only in case are refused.

## Implement and serve

```php
<?php // src/InventoryService.php
use Cairo\Context;
use Cairo\Grpc\{Code, Exception as GrpcException, ServerStream};
use Inventory\V1\{GetItemRequest, InventoryInterface, Item, ListItemsRequest};

final class InventoryService implements InventoryInterface
{
    public function GetItem(GetItemRequest $request, Context $ctx): Item
    {
        if ($request->sku === '') {
            throw new GrpcException(Code::INVALID_ARGUMENT, 'sku is required');
        }
        return new Item(sku: $request->sku, name: 'Mug', stock: 42, priceCents: 1200);
    }

    // server streaming: (request, stream, ctx)
    public function ListItems(ListItemsRequest $request, ServerStream $stream, Context $ctx): void
    {
        foreach (itemsWithStock($request->minStock) as $item) {
            $stream->send($item);
        }
    }
}
```

```php
<?php // server.php
use Cairo\Grpc\Server;
use Cairo\Middleware;

require __DIR__ . '/gen/autoload.php';
require __DIR__ . '/src/InventoryService.php';

$grpc = new Server(':9000');
$grpc->service(InventoryService::class)  // its interface names the service; no .proto file needed
    ->use(Middleware::requestId())
    ->use(Middleware::timeout(5))       // earlier of this and the client's deadline
    ->maxDuration(30);                  // cap for clients with no or a later deadline
$grpc->serve();
```

- Unary: `(Request, Context): Reply`. Server streaming:
  `(Request, ServerStream, Context): void`. Client streaming:
  `(ServerStream, Context): Reply`. Bidirectional:
  `(ServerStream, Context): void`. `recv()` returns `null` when the client is
  done; `foreach ($stream as $msg)` works.
- `service()` takes a class (made once per PHP thread, with no constructor
  arguments) or an object: `->service(new InventoryService($pool))`. A class
  that implements two generated interfaces is registered once for each:
  `->service(OrdersInterface::class, Shop::class)`. A mistake stops the
  server at its start. "implements no interface that `cairo gen` wrote" for
  code that an older Cairo generated: run `cairo gen` again.
- Without generated classes name the file and the service:
  `->proto('proto/inventory.proto')->service('inventory.v1.Inventory', Handler::class)`.
  Its methods take and return protojson-shaped arrays.
- Fail a call by throwing `Cairo\Grpc\Exception($code, $message)`: the
  client gets that code and text. **Any other exception becomes `INTERNAL`
  with the text `internal error`**, details in the log only.
- `send()` queues (64 at most, then waits); a failed write is thrown by the
  next `send()`. A client that takes no reply for 60 s ends the call with
  `CANCELLED`. 250 open calls per connection.
- Health checking (`grpc.health.v1`) is built in. Reflection is off: turn
  it on with `->reflection()` only where the port is not public.
- TLS: `->tls($certFile, $keyFile)` (files re-read on change).
- Messages over 4 MiB, or whose PHP array would pass about 32 MiB or 512
  levels, get `RESOURCE_EXHAUSTED` before PHP.
- One app can have HTTP and gRPC servers side by side, same mode.

## Call services

```php
use Cairo\Grpc\{ClientException, Code};
use Inventory\V1\{GetItemRequest, InventoryClient, ListItemsRequest};

// Build once in server.php (connections are shared across requests and threads).
$inventory = new InventoryClient(getenv('INVENTORY_ADDR') ?: 'localhost:9000', ['timeout' => 2]);
// TLS: ['tls' => true] or ['tls' => ['cafile' => ..., 'cert' => ..., 'key' => ..., 'server_name' => ...]]
// (the files are read at each handshake: a renewed certificate needs no restart)

$item = $inventory->GetItem(new GetItemRequest(sku: 'MUG-01'), ['timeout' => 0.5, 'metadata' => ['x-trace' => $id]]);
foreach ($inventory->ListItems(new ListItemsRequest(minStock: 1)) as $item) { /* ... */ }

// Without generated classes:
$client = new Cairo\Grpc\Client('greeter:9000', ['protos' => [__DIR__ . '/proto/helloworld.proto']]);
$reply = $client->call('/helloworld.Greeter/SayHello', ['name' => 'Cairo']);      // protojson array
$full  = $client->invoke('/helloworld.Greeter/SayHello', ['name' => 'Cairo']);    // ->message, ->headers, ->trailers
```

- Only the calling fiber waits; the request's deadline caps the call.
- A non-OK status throws `Cairo\Grpc\ClientException` (a
  `Grpc\Exception` subclass). **Uncaught inside a gRPC handler it becomes
  `INTERNAL` for your caller**, not the backend's status. A gateway maps
  what its caller may learn:

```php
try {
    return $this->backend->GetItem($request);
} catch (ClientException $e) {
    if ($e->getCode() === Code::NOT_FOUND) {
        throw new GrpcException(Code::NOT_FOUND, 'no such item');
    }
    throw $e;   // INTERNAL for the caller, details in the log
}
```

- Streams: server streaming is iterable; client streaming
  `send()` ... `closeAndRecv()`; bidirectional `send()`, `recv()` (null at
  end), `closeSend()`. `close()` or dropping the object cancels.
- `call()` and `toArray()` give protojson arrays: int64 fields are strings
  there (`"priceCents" => "1200"`), while generated objects have `int`.
- From HTTP, convert with `$msg->toArray()` → `Response::json(...)`.

## Test by hand

```sh
grpcurl -plaintext localhost:9000 list                       # needs ->reflection()
grpcurl -plaintext -d '{"sku":"MUG-01"}' localhost:9000 inventory.v1.Inventory/GetItem
cairo run client.php                                          # the generated client works in scripts
```
