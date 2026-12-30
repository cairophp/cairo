# A gRPC service and its client

You will write an inventory service in gRPC: a `.proto` file, PHP classes
generated from it, the service that implements it, a streaming method, and
an HTTP route that calls the service with the generated client. No
`protoc`, no `grpc` PHP extension and no `google/protobuf` package: Cairo
reads `.proto` files itself and Go serves the calls.

**You need:** Cairo ([Your first app](first-app.md) installs it). To call
the service by hand, [grpcurl](https://github.com/fullstorydev/grpcurl) is
handy but optional: the guide also calls it from PHP.

## 1. Describe the service

```proto
// proto/inventory.proto
syntax = "proto3";

package inventory.v1;

service Inventory {
  rpc GetItem (GetItemRequest) returns (Item);
  rpc ListItems (ListItemsRequest) returns (stream Item);
}

message GetItemRequest {
  string sku = 1;
}

message ListItemsRequest {
  int32 min_stock = 1;
}

message Item {
  string sku = 1;
  string name = 2;
  int32 stock = 3;
  int64 price_cents = 4;
}
```

`GetItem` is a plain call: one request, one reply. `ListItems` streams: the
client asks once and the server sends an `Item` at a time.

## 2. Generate the PHP classes

```sh
cairo gen --out gen proto/inventory.proto
```

```
cairo gen: wrote 7 files to gen (require gen/autoload.php)
```

`gen/Inventory/V1/` now has a class per message (`Item`, `GetItemRequest`,
`ListItemsRequest`) with typed properties and a named-argument constructor,
the interface your service implements (`InventoryInterface`), a typed
client (`InventoryClient`) and the compiled `.proto` file that both use
(`InventoryProto`, from 0.21). The namespace comes from the proto package;
`option php_namespace = "Acme\\Inventory";` in the file names another.
Field names become camelCase properties, as in protojson: `price_cents` is
`$item->priceCents`. Run `cairo gen` again whenever the `.proto` changes.

## 3. Implement the service

```php
<?php // src/InventoryService.php
use Cairo\Context;
use Cairo\Grpc\{Code, Exception as GrpcException, ServerStream};
use Inventory\V1\{GetItemRequest, InventoryInterface, Item, ListItemsRequest};

final class InventoryService implements InventoryInterface
{
    /** A stand-in for your database. */
    private const ITEMS = [
        'MUG-01' => ['Coffee mug', 42, 1200],
        'TEE-02' => ['T-shirt', 0, 2500],
        'CAP-03' => ['Cap', 7, 1800],
    ];

    public function GetItem(GetItemRequest $request, Context $ctx): Item
    {
        if ($request->sku === '') {
            throw new GrpcException(Code::INVALID_ARGUMENT, 'sku is required');
        }
        if (!isset(self::ITEMS[$request->sku])) {
            throw new GrpcException(Code::NOT_FOUND, "no item {$request->sku}");
        }
        return self::item($request->sku);
    }

    public function ListItems(ListItemsRequest $request, ServerStream $stream, Context $ctx): void
    {
        foreach (array_keys(self::ITEMS) as $sku) {
            $item = self::item($sku);
            if ($item->stock >= $request->minStock) {
                $stream->send($item);
            }
        }
    }

    private static function item(string $sku): Item
    {
        [$name, $stock, $price] = self::ITEMS[$sku];
        return new Item(sku: $sku, name: $name, stock: $stock, priceCents: $price);
    }
}
```

A handler receives the request as the generated class and returns the
reply as one. To fail a call, throw `Cairo\Grpc\Exception` with a gRPC
status code: the client gets that code and your text. Any other exception
ends the call with `INTERNAL` and the text `internal error`, and its
details go to the server's log only.

## 4. Serve it

```php
<?php // server.php
use Cairo\Grpc;
use Cairo\Middleware;

require __DIR__ . '/gen/autoload.php';
require __DIR__ . '/src/InventoryService.php';

$grpc = new Grpc\Server(':9000');
$grpc
    ->service(InventoryService::class)
    ->use(Middleware::timeout(5))
    ->reflection();          // lets grpcurl and Postman list the API; leave off on a public port

$grpc->serve();
```

The interface that `InventoryService` implements names the service, and the
generated code has the compiled `.proto` file, so the server needs nothing
else. Cairo 0.20.0 and older need both by name; there, write these two lines
in place of `->service(InventoryService::class)`:

```php
    ->proto(__DIR__ . '/proto/inventory.proto')
    ->service('inventory.v1.Inventory', InventoryService::class)
```

```sh
cairo run server.php
```

```
level=INFO msg="grpc server listening" addr=0.0.0.0:9000 services=1 tls=false
```

Call it with grpcurl:

```sh
grpcurl -plaintext localhost:9000 list
grpcurl -plaintext -d '{"sku":"MUG-01"}' localhost:9000 inventory.v1.Inventory/GetItem
grpcurl -plaintext -d '{"sku":"NOPE"}' localhost:9000 inventory.v1.Inventory/GetItem   # NotFound
grpcurl -plaintext -d '{"min_stock":1}' localhost:9000 inventory.v1.Inventory/ListItems
```

```json
{
  "sku": "MUG-01",
  "name": "Coffee mug",
  "stock": 42,
  "priceCents": "1200"
}
```

(`int64` fields are strings in JSON, as protobuf's JSON mapping says; in
PHP they are `int`.)

Health checks (`grpc.health.v1`) are built in, for a load balancer or
Kubernetes. Reflection is not: `->reflection()` turns it on, because it
describes every service and message to whoever reaches the port.

## 5. Call it from PHP

The generated client calls the service with the same classes. In a script:

```php
<?php // client.php
require __DIR__ . '/gen/autoload.php';

use Cairo\Grpc\{ClientException, Code};
use Inventory\V1\{GetItemRequest, InventoryClient, ListItemsRequest};

$inventory = new InventoryClient('localhost:9000', ['timeout' => 2]);

$mug = $inventory->GetItem(new GetItemRequest(sku: 'MUG-01'));
echo "{$mug->name}: {$mug->stock} in stock\n";

foreach ($inventory->ListItems(new ListItemsRequest(minStock: 1)) as $item) {
    echo "- {$item->sku} {$item->name}\n";
}

try {
    $inventory->GetItem(new GetItemRequest(sku: 'NOPE'));
} catch (ClientException $e) {
    echo $e->getCode() === Code::NOT_FOUND ? "not found\n" : "failed: {$e->getMessage()}\n";
}
```

```sh
cairo run client.php
```

```
Coffee mug: 42 in stock
- MUG-01 Coffee mug
- CAP-03 Cap
not found
```

A failed call throws `Cairo\Grpc\ClientException` with the status code.
`['timeout' => 2]` gives every call two seconds; a call can also take its
own: `$inventory->GetItem($request, ['timeout' => 0.5, 'metadata' => ['x-trace' => $id]])`.

## 6. An HTTP front for the service

Most browsers and partners speak JSON over HTTP. Add an HTTP server to the
same app that calls the gRPC service and answers in JSON:

```php
<?php // server.php
use Cairo\Grpc;
use Cairo\Grpc\{ClientException, Code};
use Cairo\Http\{Request, Response, Server};
use Cairo\Middleware;
use Inventory\V1\{GetItemRequest, InventoryClient};
use function Cairo\go;

require __DIR__ . '/gen/autoload.php';
require __DIR__ . '/src/InventoryService.php';

$grpc = new Grpc\Server(':9000');
$grpc
    ->service(InventoryService::class)
    ->use(Middleware::timeout(5))
    ->reflection();

$inventory = new InventoryClient(getenv('INVENTORY_ADDR') ?: 'localhost:9000', ['timeout' => 1]);

$http = new Server(':8080');
$http->get('/items/{sku}', function (Request $req) use ($inventory): Response {
    try {
        $item = $inventory->GetItem(new GetItemRequest(sku: $req->param('sku')));
    } catch (ClientException $e) {
        return match ($e->getCode()) {
            Code::NOT_FOUND => Response::json(['error' => 'no such item'], 404),
            Code::DEADLINE_EXCEEDED, Code::UNAVAILABLE => Response::json(['error' => 'try again'], 503),
            default => throw $e,
        };
    }
    return Response::json($item->toArray());
});

go(fn () => $grpc->serve());
$http->serve();
```

```sh
curl localhost:8080/items/MUG-01     # {"sku":"MUG-01","name":"Coffee mug","stock":42,"priceCents":"1200"}
curl -i localhost:8080/items/NOPE    # 404
```

`toArray()` gives a message in protojson's shape, the one grpcurl printed,
so it is ready for `Response::json()`. The call to the service suspends only the fiber of the HTTP request, and
the request's deadline caps it. Here both servers are one process for the
sake of the guide; in production `INVENTORY_ADDR` names the service's own
address. The client's connections are shared by every request and thread
of the process.

What a handler learns from a failed call stays with the handler: an
uncaught `ClientException` ends the HTTP request with a 500 (and a gRPC
handler's call with `INTERNAL`), with the other server's text in the log
and not in the answer. Decide, as above, what your own client may know.

## 7. Streams the other way

A client can stream too. Add to the proto:

```proto
rpc Restock (stream RestockRequest) returns (RestockSummary);

message RestockRequest { string sku = 1; int32 quantity = 2; }
message RestockSummary { int32 items = 1; int32 units = 2; }
```

regenerate with `cairo gen`, add `RestockSummary` to the `use` line of
`src/InventoryService.php`, and implement the method the interface now has:
it takes the stream and returns the summary when the client is done.

```php
public function Restock(ServerStream $stream, Context $ctx): RestockSummary
{
    $items = $units = 0;
    foreach ($stream as $request) {          // RestockRequest objects, until the client closes
        $items++;
        $units += $request->quantity;
    }
    return new RestockSummary(items: $items, units: $units);
}
```

A bidirectional method (`stream` on both sides) takes `(ServerStream $stream,
Context $ctx)`, reads with `foreach` or `recv()` and answers with `send()`
as it goes. [gRPC](grpc.md) has the generated client's side of each.

## What you built, and where to go next

A gRPC service from a `.proto` file, its health checks and reflection, a
streaming method, a PHP client and an HTTP front that maps gRPC statuses
to HTTP ones.

- TLS for the gRPC port: [HTTPS and HTTP/2](https.md#grpc).
- Metrics and traces of every call: [Watch it](observe.md).
- The details: [gRPC](grpc.md), [Middleware](middleware.md),
  [Context and deadlines](context.md).
