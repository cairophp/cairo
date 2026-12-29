<?php

declare(strict_types=1);

require_once __DIR__ . '/../store.php';

if (!ini_get('session.auto_start')) {   // too late for a session that has begun
    session_set_save_handler(new WaitingStore(), false);
}
visits();
