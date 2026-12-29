<?php
/**
 * gRPC services that are registered by their classes (test/grpc_service_test.go).
 * CAIRO_GEN is the directory that the test had `cairo gen` write, CAIRO_CASE
 * the declaration to make: a good one, or one that stops the start.
 */

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Grpc\ServerStream;
use Orders\V1\{Order, OrdersInterface};
use Stock\V1\{Item, StockInterface};

require getenv('CAIRO_GEN') . '/autoload.php';

class Orders implements OrdersInterface
{
    public function Get(Order $request, Context $ctx): Order
    {
        return new Order(id: 'order ' . $request->id, price: $request->price);
    }

    public function Watch(Order $request, ServerStream $stream, Context $ctx): void
    {
        for ($i = 1; $i <= 2; $i++) {
            $stream->send(new Order(id: "$request->id/$i"));
        }
    }

    public function Import(ServerStream $stream, Context $ctx): Order
    {
        $ids = [];
        while (($order = $stream->recv()) !== null) {
            $ids[] = $order::class . ' ' . $order->id;
        }
        return new Order(id: implode(', ', $ids));
    }
}

final class Stock implements StockInterface
{
    public function __construct(private readonly int $left)
    {
    }

    public function Find(Item $request, Context $ctx): Item
    {
        Cairo\sleep((float) ($request->left ?: 0));
        return new Item(sku: $request->sku, left: $this->left);
    }

    public function Count(ServerStream $stream, Context $ctx): Item
    {
        $skus = [];
        while (($item = $stream->recv()) !== null) {
            $skus[] = $item::class . ' ' . $item->sku;
        }
        return new Item(sku: implode(', ', $skus), left: $this->left);
    }
}

/** One class for both services: each has streaming methods. */
final class Shop extends Orders implements StockInterface
{
    public function Find(Item $request, Context $ctx): Item
    {
        return new Item(sku: "shop $request->sku", left: 7);
    }

    public function Count(ServerStream $stream, Context $ctx): Item
    {
        return (new Stock(7))->Count($stream, $ctx);
    }
}

/** A handler with no generated interface: messages are arrays. */
final class Plain
{
    /** @param array<string, mixed> $request */
    public function Get(array $request, Context $ctx): array
    {
        return ['id' => 'plain ' . $request['id']];
    }
}

abstract class NotYet extends Orders
{
}

$app = (new App())->concurrency(getenv('CAIRO_MODE') ?: 'fibers');
$grpc = $app->grpc((string) getenv('CAIRO_GRPC'));
if (getenv('CAIRO_REFLECTION')) {
    $grpc->reflection();
}
$proto = __DIR__ . '/orders/service.proto';

match ((string) getenv('CAIRO_CASE')) {
    'classes' => $grpc->service(Orders::class)->service(new Stock(3)),
    'one class' => $grpc->service(OrdersInterface::class, Shop::class)->service(StockInterface::class, new Shop()),
    'by name' => $grpc->proto($proto)->service('orders.v1.Orders', Plain::class)->service(new Stock(3)),

    'no class' => $grpc->service('Ordres'),
    'plain' => $grpc->service(Plain::class),
    'abstract' => $grpc->service(NotYet::class),
    'arguments' => $grpc->service(Stock::class),
    'two services' => $grpc->service(Shop::class),
    'other interface' => $grpc->service(StockInterface::class, Orders::class),
    'not generated' => $grpc->service(Cairo\Resettable::class, Orders::class),
    'object first' => $grpc->service(new Orders(), Orders::class),
    'twice' => $grpc->service(Orders::class)->service(new Orders()),
    'twice by name' => $grpc->proto($proto)->service(Orders::class)->service('orders.v1.Orders', Plain::class),
    'no proto' => $grpc->service('orders.v1.Orders', Plain::class),
};

return $app;
