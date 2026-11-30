#!/usr/bin/env bash
# run.sh KIND ENTRIES [N]: one extension at the three levels, on one PHP thread.
# stress.sh is the same kind 40 at a time at the concurrent level.
# Runs inside the cairo container of compose.yml.
set -euo pipefail
kind="$1"; entries="$2"; n="${3:-5}"
here="$(cd "$(dirname "$0")" && pwd)"

for level in ${LEVELS:-off turns concurrent}; do
  LV="$level" EXT="$entries" cairo serve "$here/server.php" >"/tmp/server-$kind-$level.log" 2>&1 &
  pid=$!
  for _ in $(seq 50); do curl -fsS -o /dev/null 127.0.0.1:8093/ping 2>/dev/null && break; sleep 0.1; done
  printf '%-10s %-11s one alone    %s\n' "$kind" "$level" "$(curl -sS -m 90 "127.0.0.1:8093/own?k=$kind&n=1" 2>&1)"
  for _ in $(seq "${ROUNDS:-1}"); do
    printf '%-10s %-11s %2d, own      %s\n' "$kind" "$level" "$n" "$(curl -sS -m 90 "127.0.0.1:8093/own?k=$kind&n=$n" 2>&1)"
  done
  if [ "${SHARED:-1}" = 1 ]; then
    curl -sS -m 60 -o "/tmp/shared-$kind-$level.txt" "127.0.0.1:8093/shared?k=$kind&n=$n" 2>&1 &
    shared=$!
    sleep 2
    # A thread that a shared connection froze answers nothing else either.
    ping="$(curl -sS -m 3 -o /dev/null -w '%{http_code}' 127.0.0.1:8093/ping 2>/dev/null || true)"
    wait "$shared" || true
    printf '%-10s %-11s %2d, shared   %s (ping meanwhile: %s)\n' "$kind" "$level" "$n" "$(tr -d '\n' <"/tmp/shared-$kind-$level.txt")" "${ping:-none}"
  fi
  kill "$pid" 2>/dev/null || true
  sleep 0.5
  kill -9 "$pid" 2>/dev/null || true
  wait "$pid" 2>/dev/null || true
done
