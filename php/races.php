<?php
/**
 * Config::detectRaces(): the detector has to be there before PHP compiles any
 * code, so a program that asks for it in a process without ends here, and the
 * process starts anew with it (cmd/cairo/races.go).
 */

declare(strict_types=1);

namespace Cairo\Internal {

    use Cairo\App;

    Main::onSetting('detectRaces', static function (App $app): void {
        $asked = $app->spec()['extensions']['races'];
        if ($asked['on'] && Go::callNow('races.ask', $asked)) {
            exit(0);
        }
    });
}
