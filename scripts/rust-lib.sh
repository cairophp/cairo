#!/usr/bin/env bash
# Builds the Rust library of a package for a cairo binary to link:
#
#   scripts/rust-lib.sh DIR [OUT]
#
# DIR has the package (a staticlib built on rust/cairo) and OUT is where
# cargo builds (default: DIR/target). The library is left as
# OUT/libcairo_rust.a, which cmd/cairo/rust.go links (the build tag rust).
#
# cargo builds as the package's Cargo.lock says and not otherwise
# (--locked). LLVM's bitcode is taken out of the archive: the standard
# library's objects carry it for link-time optimization, the linker has no
# use for it, and Go refuses to link an archive that has it.
set -euo pipefail

dir="${1:?usage: rust-lib.sh DIR [OUT]}"
out="${2:-$dir/target}"
for file in Cargo.toml Cargo.lock; do
	if [ ! -f "$dir/$file" ]; then
		echo "rust-lib: $dir has no $file: a library is built from a package with its lock file" >&2
		exit 1
	fi
done
# What an earlier build of another package left there is not this one's.
rm -f "$out"/release/*.a
cargo build --release --locked --manifest-path "$dir/Cargo.toml" --target-dir "$out"
libs=("$out"/release/*.a)
if [ "${#libs[@]}" != 1 ] || [ ! -f "${libs[0]}" ]; then
	echo "rust-lib: the package in $dir builds no library, or more than one, in $out/release: its Cargo.toml needs crate-type = [\"staticlib\"]" >&2
	exit 1
fi
objcopy --remove-section=.llvmbc --remove-section=.llvmcmd "${libs[0]}" "$out/libcairo_rust.a"
