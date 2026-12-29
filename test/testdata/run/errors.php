<?php

// What a handler cannot have a copy of, a case each.

use Cairo\Channel;
use Cairo\Http\Response;
use Cairo\Http\Server;

$s = new Server(getenv('CAIRO_HTTP'));
switch ($argv[1]) {
    case 'pdo':
        $db = new PDO('sqlite::memory:');
        $s->get('/', fn () => Response::text((string) $db->query('select 1')->fetchColumn()));
        break;
    case 'reference':
        $n = 0;
        $s->get('/', function () use (&$n) {
            return Response::text((string) ++$n);
        });
        break;
    case 'channel':
        $c = new Channel(1);
        $s->get('/', fn () => Response::text((string) $c->recv()));
        break;
    case 'file':
        $f = fopen('php://memory', 'w');
        $s->get('/', fn () => Response::text((string) fwrite($f, 'x')));
        break;
    case 'same line':
        ini_set('opcache.enable', '0');   // so PHP compiles the file at each include
        $routes = include __DIR__ . '/twice.php';
        include __DIR__ . '/twice.php';
        $s->get('/b', $routes[1]);
        break;
    case 'no name':
        $o = new class {
            public int $n = 1;
        };
        $s->get('/', fn () => Response::text((string) $o->n));
        break;
    case 'closure of no name':
        $o = new class {
            public function handler(): Closure { return static fn () => Response::text('x'); }
        };
        $s->get('/', $o->handler());
        break;
    case 'late server':
        Cairo\go(fn () => $s->serve());
        Cairo\sleep(0.3);
        new Server('127.0.0.1:0');
        break;
    case 'late route':
        Cairo\go(fn () => $s->serve());
        Cairo\sleep(0.3);
        $s->get('/late', fn () => Response::text('late'));
        break;
    case 'twice':
        Cairo\go(fn () => $s->serve());
        break;
}
$s->serve();
