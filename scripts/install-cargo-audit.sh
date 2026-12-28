#!/usr/bin/env bash
# Builds cargo-audit, which looks up the crates of a Cargo.lock among the
# known vulnerabilities (cairo-build --with-rust), from the lock file of its
# release, with the cargo that is first in the path.
#
#   scripts/install-cargo-audit.sh prefix
set -euo pipefail

CARGO_AUDIT_VERSION=0.23.0
PREFIX="$1"

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
cargo install cargo-audit --locked --version "$CARGO_AUDIT_VERSION" --root "$PREFIX" --target-dir "$work"
"$PREFIX/bin/cargo-audit" --version
