#!/usr/bin/env bash
# deadcode.sh - fails when cmd/focus or internal/cli gains a function no
# program or test can reach.
#
# Known findings live in scripts/deadcode_baseline.txt, one "<file>: <func>"
# per line, so the check can be switched on before they are cleaned up. Remove
# a line when its function is deleted; never add one for new code.
set -euo pipefail

ROOT_DIR="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT_DIR"

DEADCODE_VERSION="${DEADCODE_VERSION:-v0.54.0}"
baseline="scripts/deadcode_baseline.txt"

found="$(go run "golang.org/x/tools/cmd/deadcode@${DEADCODE_VERSION}" -test \
  -filter 'stellar-focus/(cmd/focus|internal/cli)$' ./cmd/focus ./internal/cli \
  | sed -E 's/:[0-9]+:[0-9]+: unreachable func: /: /' | sort)"
known="$(grep -vE '^(#|$)' "$baseline" | sort)"

new="$(comm -23 <(printf '%s\n' "$found" | sed '/^$/d') <(printf '%s\n' "$known"))"
gone="$(comm -13 <(printf '%s\n' "$found" | sed '/^$/d') <(printf '%s\n' "$known"))"

status=0
if [ -n "$new" ]; then
  echo "::error::unreachable functions in cmd/focus or internal/cli:"
  printf '%s\n' "$new" | sed 's/^/  /'
  echo "Delete them, or call them from code or a test."
  status=1
fi
if [ -n "$gone" ]; then
  echo "::error::$baseline lists functions that are no longer dead code; remove these lines:"
  printf '%s\n' "$gone" | sed 's/^/  /'
  status=1
fi
[ "$status" -eq 0 ] && echo "deadcode: no new unreachable functions"
exit "$status"
