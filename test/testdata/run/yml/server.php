<?php

// The servers of this program get their settings from the cairo.yml that the
// test writes, by their addresses.

use Cairo\Http\Response;
use Cairo\Http\Server;

use function Cairo\go;

$api = new Server(getenv('CAIRO_HTTP'));
$api->get('/', fn () => Response::text(str_repeat('api ', 1000)));
$other = new Server(getenv('CAIRO_OTHER'));
$other->get('/', fn () => Response::text('precision ' . ini_get('precision')));
go(fn () => $other->serve());
echo "serving\n";
$api->serve();
echo "end\n";
