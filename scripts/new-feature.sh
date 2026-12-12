#!/usr/bin/env bash
# Start a feature the way AGENTS.md requires: a fresh branch from main.
#   ./scripts/new-feature.sh jog-shortcuts
source "$(dirname "$0")/lib.sh"
[ "$#" -eq 1 ] || { echo "usage: $0 <feature-name>" >&2; exit 1; }
name="feature/$1"
git checkout main 2>/dev/null || git checkout master
git pull --ff-only 2>/dev/null || true
git checkout -b "$name"
echo "On $name. Next: write the failing unit test + e2e test, implement, ./scripts/check.sh, commit, push."
