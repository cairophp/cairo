<?php

declare(strict_types=1);

namespace App;

use Cairo\Http\Response;

trait Shared
{
    public function ofATrait(): \Closure { return fn () => Response::text('trait'); } public function other(): \Closure { return fn () => Response::text('other'); }
}

final class Routes
{
    use Shared;

    public static function ofAMethod(): \Closure
    {
        return fn () => Response::text('method');
    }
}
