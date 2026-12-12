#!/usr/bin/env bash
# Unit tests (fast, no hardware). Add -race on Linux/macOS: RACE=1 ./scripts/test.sh
source "$(dirname "$0")/lib.sh"
ensure_deps
FLAGS=(-count=1)
[ "${RACE:-0}" = "1" ] && FLAGS+=(-race)
go test "${FLAGS[@]}" $(go list ./... | grep -v '/e2e$')
