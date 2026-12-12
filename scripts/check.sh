#!/usr/bin/env bash
# Everything that must pass before a commit or push: format, vet, unit tests, e2e.
#   ./scripts/check.sh           full check
#   ./scripts/check.sh --quick   format + vet + build only
source "$(dirname "$0")/lib.sh"
ensure_deps
unformatted="$(gofmt -l . || true)"
if [ -n "$unformatted" ]; then
  echo "gofmt needed on:" >&2; echo "$unformatted" >&2; exit 1
fi
go vet -composites=false ./...
go build ./...
if [ "${1:-}" = "--quick" ]; then exit 0; fi
go test -count=1 ./...
echo "✔ all checks passed"
