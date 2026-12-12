#!/usr/bin/env bash
# Build a release for this machine, or for several platforms.
#   ./scripts/build.sh                                 # this machine
#   ./scripts/build.sh linux/amd64,windows/amd64       # cross build (no cgo needed)
#   ./scripts/build.sh darwin/arm64,darwin/amd64       # macOS apps need a Mac for signing/dmg
# Output goes to ./out/<os>-<arch>/ (installers, app bundles, archives).
source "$(dirname "$0")/lib.sh"
ensure_deps
"$ROOT/scripts/check.sh" --quick
if [ "$#" -ge 1 ] && [ -n "$1" ]; then
  go tool mygo build -platform "$1" "${@:2}"
else
  go tool mygo build
fi
echo "→ release files are in $ROOT/out"
