<?php

// A gearman worker that gives back what it gets, over a direct connection.

declare(strict_types=1);

$worker = new GearmanWorker();
$worker->addServer('gearmand', 4730);
$worker->addFunction('echo', fn (GearmanJob $job): string => $job->workload());
while ($worker->work()) {
}
