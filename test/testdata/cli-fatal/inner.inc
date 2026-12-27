<?php

declare(strict_types=1);

$inner = 'set by the included file';
trigger_error('the included file gives up', E_USER_ERROR);
