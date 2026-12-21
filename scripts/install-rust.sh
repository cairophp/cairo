#!/usr/bin/env bash
# Installs Rust into the builder image, for an app's library in Rust
# (cairo-build --with-rust): the compiler, cargo and the standard library
# of this machine, from Rust's own release, and cargo-audit, which looks up
# the crates of a Cargo.lock among the known vulnerabilities.
#
#   scripts/install-rust.sh [prefix]     (default: /usr/local)
#
# The release is pinned as the C libraries of scripts/build-static.sh are,
# with the SHA-256 of each archive: another version needs its own four.
# cargo-audit is built from the lock file of its release.
set -euo pipefail

RUST_VERSION=1.100.1
CARGO_AUDIT_VERSION=0.23.0
PREFIX="${1:-/usr/local}"

libc=musl
if getconf GNU_LIBC_VERSION > /dev/null 2>&1; then libc=gnu; fi
target="$(uname -m)-unknown-linux-$libc"
case "$target" in
  x86_64-unknown-linux-gnu) sha256=cf0d1dc00dbccc0bc63ec0bdb3da8bafe3e969cb3fbfa36dc5e6205467a50fea ;;
  aarch64-unknown-linux-gnu) sha256=480fe52727ce7372f0b2597c24e462bb3f25d1dc534a05c3e003cf7254e69153 ;;
  x86_64-unknown-linux-musl) sha256=cbc3c78ee08680fd0132d1cee0554e89a8f0160ca10a264c5286317538087029 ;;
  aarch64-unknown-linux-musl) sha256=10afd714464f6d80c5bafb3e2fb18baffb5bfbf49735956d4d6e1114436a9659 ;;
  *) echo "install-rust: no release of Rust is pinned for $target" >&2; exit 1 ;;
esac

work="$(mktemp -d)"
trap 'rm -rf "$work"' EXIT
name="rust-$RUST_VERSION-$target"
curl -fsSL --retry 5 --retry-delay 2 --retry-all-errors -o "$work/$name.tar.xz" "https://static.rust-lang.org/dist/$name.tar.xz"
sum="$(sha256sum "$work/$name.tar.xz" | cut -d' ' -f1)"
[ "$sum" = "$sha256" ] || { echo "$name.tar.xz has SHA-256 $sum, expected $sha256" >&2; exit 1; }
tar -xf "$work/$name.tar.xz" -C "$work"
"$work/$name/install.sh" --prefix="$PREFIX" --components="rustc,cargo,rust-std-$target" --disable-ldconfig

# cargo runs the rustc that is first in the path.
export PATH="$PREFIX/bin:$PATH"
cargo install cargo-audit --locked --version "$CARGO_AUDIT_VERSION" --root "$PREFIX" --target-dir "$work/audit"
rustc --version
cargo audit --version
