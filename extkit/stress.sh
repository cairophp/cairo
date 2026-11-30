#!/usr/bin/env bash
# stress.sh KIND ENTRIES: 40 fibers at once, five rounds, at the concurrent level.
set -euo pipefail
LEVELS=concurrent SHARED=0 ROUNDS=5 exec "$(dirname "$0")/run.sh" "$1" "$2" 40
