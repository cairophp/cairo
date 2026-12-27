<?php

// The server's name as PHP has it: the Host header without its port.

header('Content-Type: application/json');
echo json_encode(['name' => $_SERVER['SERVER_NAME'], 'host' => $_SERVER['HTTP_HOST'] ?? null]);
