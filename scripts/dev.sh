#!/usr/bin/env bash
# Run the app in development mode with live reload.
#   ./scripts/dev.sh
source "$(dirname "$0")/lib.sh"
ensure_deps
exec go tool mygo dev "$@"
