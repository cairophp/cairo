#!/usr/bin/env bash
# Builds the Rust library of a crate for a cairo binary to link:
#
#   scripts/rust-lib.sh DIR
#
# DIR has the crate (a staticlib built on rust/cairo). cargo builds it as
# its Cargo.lock says, and LLVM's bitcode is taken out of the archive:
# the standard library's objects carry it for link-time optimization, the
# linker has no use for it, and Go refuses to link an archive that has it.
set -euo pipefail

dir="${1:?usage: rust-lib.sh DIR}"
cargo build --release --locked --manifest-path "$dir/Cargo.toml"
for lib in "$dir"/target/release/*.a; do
	objcopy --remove-section=.llvmbc --remove-section=.llvmcmd "$lib"
done
