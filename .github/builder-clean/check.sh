#!/usr/bin/env bash
# Usage: check.sh IMAGE VERSION [nobuild]: the cleaned builder image IMAGE
# has no .git of the source and no credential of git anywhere, its entry
# point answers, and (unless nobuild: an image of another architecture,
# which runs under emulation) it builds a binary whose `cairo version` is
# VERSION.
set -euo pipefail
image="$1" version="$2"
docker pull -q "$image"
docker run --rm --entrypoint sh "$image" -c '
  test ! -e /src/.git || { echo "/src/.git is there" >&2; exit 1; }
  if grep -rIl --exclude-dir=proc --exclude-dir=sys -i extraheader / 2>/dev/null | grep "/\.git/"; then
    echo "a git config with a credential" >&2; exit 1
  fi'
usage="$(docker run --rm "$image" --help 2>&1 || true)" # its usage, and status 2
grep -q '^usage: cairo-build' <<<"$usage"
if [ "${3:-}" != nobuild ]; then
  test "$(docker run --rm --entrypoint sh "$image" -c 'cairo-build -o /tmp/cairo >/dev/null 2>&1 || /src/scripts/cairo-build -o /tmp/cairo >/dev/null; /tmp/cairo version | head -n 1')" = "cairo $version"
fi
echo "$image: clean"
