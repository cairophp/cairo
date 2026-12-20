#!/usr/bin/env bash
# Usage: check.sh IMAGE VERSION [PLATFORM]: the cleaned builder image IMAGE
# has no .git of the source and no credential of git anywhere, its entry
# point answers, and it builds a binary whose `cairo version` is VERSION.
# PLATFORM is the runner's, linux/amd64, unless another is named: such an
# image runs under emulation, too slowly for a build, so it builds nothing.
# An index of one architecture has nothing for another to pull: name it.
set -euo pipefail
image="$1" version="$2" platform="${3:-linux/amd64}"
run() { docker run --rm --platform "$platform" "$@"; }
docker pull -q --platform "$platform" "$image"
run --entrypoint sh "$image" -c '
  test ! -e /src/.git || { echo "/src/.git is there" >&2; exit 1; }
  if grep -rIl --exclude-dir=proc --exclude-dir=sys -i extraheader / 2>/dev/null | grep "/\.git/"; then
    echo "a git config with a credential" >&2; exit 1
  fi'
usage="$(run "$image" --help 2>&1 || true)" # its usage, and status 2
grep -q '^usage: cairo-build' <<<"$usage"
if [ "$platform" = linux/amd64 ]; then
  test "$(run --entrypoint sh "$image" -c 'cairo-build -o /tmp/cairo >/dev/null 2>&1 || /src/scripts/cairo-build -o /tmp/cairo >/dev/null; /tmp/cairo version | head -n 1')" = "cairo $version"
fi
echo "$image: clean"
