#!/usr/bin/env bash
# Copies the docs, as Markdown for coding agents, into the skill that
# `cairo skills publish` writes (internal/skills/cairo/docs), so an app's
# agents have the docs of the release its binary is. Run it before a release,
# on a checkout of cairophp/docs at the commit that documents it:
#   scripts/skills-docs.sh ../docs
# The docs' own build makes the Markdown (site/agents.py): links between
# pages are to files of the one folder, and illustrations are text.
set -euo pipefail

docs="$(cd "${1:?usage: scripts/skills-docs.sh DOCS_CHECKOUT}" && pwd)"
here="$(cd "$(dirname "$0")/.." && pwd)"
out="$(mktemp -d)"
trap 'rm -rf "$out"' EXIT

cp -R "$docs/site" "$out/site"
python3 "$out/site/build.py" "$docs" >/dev/null
target="$here/internal/skills/cairo/docs"
rm -rf "$target"
cp -R "$out/site/out/pages/md" "$target"
echo "copied $(find "$target" -name '*.md' | wc -l) pages of $(git -C "$docs" rev-parse --short HEAD) into $target"
