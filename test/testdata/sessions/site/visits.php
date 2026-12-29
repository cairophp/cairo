<?php

declare(strict_types=1);

require_once __DIR__ . '/../store.php';

session_set_save_handler(new WaitingStore(), false);
visits();
