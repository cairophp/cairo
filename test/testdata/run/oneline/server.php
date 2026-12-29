<?php

// A program with several closures on one line: each thread must have, for each
// route, the one that the program gave it.

use Cairo\Http\{Response, Server};
use Cairo\Sync\Mutex;

final class Page
{
    public static function pair(): array
    {
        return [fn () => Response::text('method 1'), fn () => Response::text('method 2')];
    }
}

function pair(): array
{
    return [fn () => Response::text('function 1'), fn () => Response::text('function 2')];
}

$lock = Mutex::named('oneline');
$s = new Server(getenv('CAIRO_HTTP'));
$s->get('/nested', fn () => $lock->with(fn () => Response::text('nested')));
$inner = (fn () => fn () => fn () => Response::text('innermost'))()();
$s->get('/inner', $inner);
$s->get('/a', fn () => Response::text('a'))->get('/b', fn () => Response::text('b'))->get('/c', fn () => Response::text('c'));
// An arrow function takes $late along, which is not set here; and $typo, which never is.
$s->get('/assigns', fn () => Response::text(($late = 'assigned') . (fn () => " and $late")()));
$s->get('/typo', fn () => Response::text('[' . $typo . ']'));
foreach ([...pair(), ...Page::pair()] as $i => $handler) {
    $s->get("/pair/$i", $handler);
}
foreach (require __DIR__ . '/routes.php' as $path => $handler) {
    $s->get($path, $handler);
}
$s->serve();
