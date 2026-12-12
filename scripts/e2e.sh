#!/usr/bin/env bash
# End-to-end journeys against the simulated GRBL plotter (no hardware needed).
source "$(dirname "$0")/lib.sh"
ensure_deps
FLAGS=(-count=1)
[ "${RACE:-0}" = "1" ] && FLAGS+=(-race)
go test "${FLAGS[@]}" -v ./e2e/...
