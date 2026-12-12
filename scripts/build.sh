#!/usr/bin/env bash
# Build the release, packaged for this machine, or for every platform.
#
#   ./scripts/build.sh              # this platform, into build/<os>-<arch>/
#   ./scripts/build.sh --all        # macOS, Windows and Linux in one run
#   ./scripts/build.sh --test       # tests first, then this platform
set -euo pipefail

cd "$(dirname "$0")/.."

if ! command -v go >/dev/null 2>&1; then
  echo "Go is not installed. Install Go 1.27 or later from https://go.dev/dl/" >&2
  exit 1
fi

if ! grep -q "tool github.com/egoist/mygo/cmd/mygo" go.mod; then
  echo "Adding the mygo CLI to the module..." >&2
  go get -tool github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.10
fi

for arg in "$@"; do
  case "$arg" in
    --test)
      echo "Testing before the build..."
      go test ./... -count=1
      ;;
    --all)
      echo "Building for macOS, Windows and Linux..."
      go tool mygo build -platform darwin/universal,windows/amd64,linux/amd64
      echo "Done. The apps are in build/"
      exit 0
      ;;
    --help|-h)
      sed -n '2,7p' "$0"
      exit 0
      ;;
    *) ;;
  esac
done

echo "Building for this machine..."
go tool mygo build
echo "Done. The app is in build/"
