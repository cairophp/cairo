#!/usr/bin/env bash
# The profile that PHP is compiled with for a release: the line of
# scripts/pgo-profiles for a PHP version, libc and architecture.
#
#   scripts/pgo-profile.sh 8.6.1 musl amd64
#
# prints the word scratch (no profile) or the image of one by its digest,
# which is what Dockerfile.static and Dockerfile.gnu take as PGO_PROFILE.
# It stops on anything else: the value is the image of a FROM, so it is one
# of this repository's profiles by a digest, never a tag or another image.
set -euo pipefail

if [ $# -ne 3 ]; then
  echo "usage: $0 PHP_VERSION musl|gnu amd64|arm64" >&2
  exit 1
fi
file="$(dirname "$0")/pgo-profiles"

if ! profile="$(awk -v php="$1" -v libc="$2" -v arch="$3" '
  /^[ \t]*(#|$)/ { next }
  $1 == php && $2 == libc && $3 == arch { found++; fields = NF; profile = $4 }
  END { if (found != 1 || fields != 4) exit 1; print profile }
' "$file")"; then
  echo "$file: want one line \"$1 $2 $3 <profile>\"" >&2
  exit 1
fi

if [ "$profile" != scratch ] && ! [[ "$profile" =~ ^ghcr\.io/cairophp/cairo-pgo@sha256:[0-9a-f]{64}$ ]]; then
  echo "$file: the profile of PHP $1, $2, $3 is neither scratch nor ghcr.io/cairophp/cairo-pgo@sha256:<digest>" >&2
  exit 1
fi
echo "$profile"
