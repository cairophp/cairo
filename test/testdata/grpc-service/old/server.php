<?php
/**
 * An app whose generated code is from before the interface named its service:
 * the interface has the messages of its streaming methods itself, and
 * server.php names the .proto file and the service. It must go on working.
 */

declare(strict_types=1);

use Cairo\App;
use Cairo\Context;
use Cairo\Grpc\ServerStream;

final class Order
{
    public function __construct(public string $id = '')
    {
    }

    /** @param array<string, mixed> $data */
    public static function fromArray(array $data): self
    {
        return new self($data['id'] ?? '');
    }

    /** @return array<string, mixed> */
    public function toArray(): array
    {
        return ['id' => $this->id];
    }
}

interface OrdersInterface
{
    public const STREAMING = [
        'Watch' => [Order::class, Order::class],
        'Import' => [Order::class, Order::class],
    ];

    public function Get(Order $request, Context $ctx): Order;
}

final class Orders implements OrdersInterface
{
    public function Get(Order $request, Context $ctx): Order
    {
        return new Order("old $request->id");
    }

    public function Import(ServerStream $stream, Context $ctx): Order
    {
        $ids = [];
        while (($order = $stream->recv()) !== null) {
            $ids[] = $order::class . ' ' . $order->id;
        }
        return new Order(implode(', ', $ids));
    }
}

$app = new App();
$grpc = $app->grpc((string) getenv('CAIRO_GRPC'))->proto(__DIR__ . '/../orders/service.proto');
if (getenv('CAIRO_CASE') === 'alone') {
    $grpc->service(Orders::class);
} else {
    $grpc->service('orders.v1.Orders', Orders::class);
}
return $app;
