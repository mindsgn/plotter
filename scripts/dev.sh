#!/usr/bin/env bash
# Run the app in development, with live reload on every Go change.
#
#   ./scripts/dev.sh              # real plotter over the serial port
#   ./scripts/dev.sh --virtual    # a virtual plotter, no hardware needed
#   ./scripts/dev.sh --test       # unit and end-to-end tests, then exit
set -euo pipefail

cd "$(dirname "$0")/.."

if ! command -v go >/dev/null 2>&1; then
  echo "Go is not installed. Install Go 1.27 or later from https://go.dev/dl/" >&2
  exit 1
fi

virtual=0
for arg in "$@"; do
  case "$arg" in
    --virtual) virtual=1 ;;
    --test) go test ./... -count=1; exit $? ;;
    *) ;;
  esac
done

# The CLI is a tool of the module, so Go runs the version go.mod pins.
if ! grep -q "tool github.com/egoist/mygo/cmd/mygo" go.mod; then
  echo "Adding the mygo CLI to the module..." >&2
  go get -tool github.com/egoist/mygo/cmd/mygo@v1.0.0-beta.10
fi

if [ "$virtual" = "1" ]; then
  echo "Starting with a virtual plotter: connect to any port name."
  LYPLOTTER_VIRTUAL=1 exec go tool mygo dev "$@"
fi
exec go tool mygo dev "$@"
