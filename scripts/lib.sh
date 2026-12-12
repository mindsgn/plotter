#!/usr/bin/env bash
# Shared helpers. Sourced by the other scripts.
set -euo pipefail
ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

need_go() {
  if ! command -v go >/dev/null 2>&1; then
    echo "Go is not installed. Install Go 1.27.3 or newer from https://go.dev/dl/" >&2
    exit 1
  fi
}

# go.sum is not committed until you run this once with network access.
ensure_deps() {
  need_go
  if [ ! -f go.sum ]; then
    echo "→ first run: resolving dependencies (go mod tidy)"
    go mod tidy
  fi
}
