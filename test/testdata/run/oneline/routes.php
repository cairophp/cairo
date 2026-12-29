<?php

use Cairo\Http\Response;

return ['/file/1' => fn () => Response::text('file 1'), '/file/2' => fn () => Response::text('file 2')];
