#!/bin/bash
# check_pins.sh - Checks that go.mod requires sibling stellar-optics modules at
# tagged versions rather than pseudo-versions, which name a commit nobody
# released and which Dependabot does not move forward.
#
# Usage: check_pins.sh [--warn] [go.mod]
#   --warn  report a pseudo-version without failing

set -euo pipefail

level=error
if [ "${1:-}" = "--warn" ]; then
  level=warning
  shift
fi
gomod="${1:-$(cd "$(dirname "$0")/.." && pwd)/go.mod}"

# A pseudo-version ends in a UTC timestamp and a 12-digit commit prefix. Both
# the one-line and the block form of require put the version after the path.
pseudo="$(grep -E '^[^/]*github\.com/stellar-optics/[^ ]+ v[^ ]*[0-9]{14}-[0-9a-f]{12}' "$gomod" || true)"

if [ -z "$pseudo" ]; then
  echo "every stellar-optics requirement is a tagged version"
  exit 0
fi

while read -r line; do
  echo "::${level} file=go.mod::pseudo-version: ${line#require }; require a tagged release before this reaches main"
done <<< "$pseudo"

[ "$level" = warning ]
