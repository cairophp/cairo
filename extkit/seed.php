<?php

// Fills the servers, over direct connections: key k<i> holds v<i>, document
// <i> holds v<i>, queue q<i> holds one message v<i>. Skips what is not loaded.

declare(strict_types=1);

const N = 60;

if (extension_loaded('memcached')) {
    $m = new Memcached();
    $m->addServer('memcached', 11211);
    for ($i = 1; $i <= N; $i++) {
        $m->set("k$i", "v$i");
    }
    echo 'memcached: ', $m->get('k7'), "\n";
}
if (extension_loaded('redis')) {
    $r = new Redis();
    $r->connect('redis', 6379);
    for ($i = 1; $i <= N; $i++) {
        $r->set("k$i", "v$i");
    }
    echo 'redis: ', $r->get('k7'), "\n";
}
if (extension_loaded('mongodb')) {
    $mongo = new MongoDB\Driver\Manager('mongodb://mongo:27017/?directConnection=true');
    $bulk = new MongoDB\Driver\BulkWrite();
    for ($i = 1; $i <= N; $i++) {
        $bulk->update(['_id' => $i], ['$set' => ['v' => "v$i"]], ['upsert' => true]);
    }
    $mongo->executeBulkWrite('kit.t', $bulk);
    foreach ($mongo->executeQuery('kit.t', new MongoDB\Driver\Query(['_id' => 7])) as $doc) {
        echo 'mongodb: ', $doc->v, "\n";
    }
}
if (extension_loaded('amqp')) {
    $c = new AMQPConnection(['host' => 'rabbitmq', 'port' => 5672, 'login' => 'kit', 'password' => 'kit']);
    $c->connect();
    $channel = new AMQPChannel($c);
    $exchange = new AMQPExchange($channel);
    for ($i = 1; $i <= N; $i++) {
        $queue = new AMQPQueue($channel);
        $queue->setName("q$i");
        $queue->declareQueue();
        $queue->purge();
        $exchange->publish("v$i", "q$i");
    }
    echo "amqp: seeded\n";
}
