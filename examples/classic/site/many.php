<?php

// More tasks at once than a quiet thread keeps fibers for: each async() is
// a fiber, which waits for its next task when this one is done, and the
// thread's next request starts with none of them.

$tasks = [];
for ($i = 0; $i < 100; $i++) {
    $tasks[] = Cairo\async(static function () use ($i): int {
        usleep(50_000);
        return $i;
    });
}
$sum = 0;
foreach ($tasks as $task) {
    $sum += Cairo\await($task);
}
echo $sum, "\n";
