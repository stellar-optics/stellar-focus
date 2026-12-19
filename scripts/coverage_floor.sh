#!/bin/bash
# coverage_floor.sh - Checks that per-package coverage meets minimum thresholds.
# Fails with exit code 1 if any package drops below its threshold.
# Thresholds live in coverage_thresholds.txt.

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"

exec python3 "$SCRIPT_DIR/check_coverage.py" "$@"
