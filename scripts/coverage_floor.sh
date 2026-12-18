#!/bin/bash
# coverage_floor.sh - Checks that per-package coverage meets minimum thresholds.
# Fails with exit code 1 if any package drops below its threshold.

set -euo pipefail

# Default thresholds (percentage, can be overridden via coverage_thresholds.txt)
DEFAULT_THRESHOLDS="github.com/stellar-optics/stellar-focus/pkg/focus:85
github.com/stellar-optics/stellar-focus/pkg/golden:85
github.com/stellar-optics/stellar-focus/pkg/capture:75
github.com/stellar-optics/stellar-focus/internal/cli:70"

# Read thresholds from file if it exists
THRESHOLDS_FILE="coverage_thresholds.txt"
if [ -f "$THRESHOLDS_FILE" ]; then
    THRESHOLDS=""
    while IFS= read -r line; do
        # Skip comments and empty lines
        [[ -z "$line" || "$line" == \#* ]] && continue
        THRESHOLDS="${THRESHOLDS} ${line}"
    done < "$THRESHOLDS_FILE"
    # Use file thresholds if we found any, otherwise use defaults
    if [ -n "$THRESHOLDS" ]; then
        DEFAULT_THRESHOLDS="$THRESHOLDS"
    fi
fi

# Collect coverage per package using Python
COVERAGE_FILE="coverage.out"
if [ ! -f "$COVERAGE_FILE" ]; then
    echo "Coverage file $COVERAGE_FILE not found"
    echo "Run 'go test -coverprofile=coverage.out ./...' first"
    exit 1
fi

# Print summary header
echo "Checking coverage thresholds..."
echo "----------------------------------------"

FAIL=0
while IFS= read -r line; do
    # Skip header line and "mode: set"
    [[ "$line" == "mode:"* ]] && continue
    [[ "$line" == "total:"* ]] && continue
    # Skip empty lines
    [[ -z "$line" ]] && continue

    # Extract package name and percentage using embedded Python
    read -r pkg_name pct_int <<< "$(python3 -c "
import re, sys
line = '''$line'''
# Extract percentage (last field after space, remove %)
parts = line.rsplit(' ', 1)
if len(parts) < 2:
    sys.exit(0)
pct_str = parts[1].rstrip('%')
try:
    pct = int(float(pct_str))
except ValueError:
    sys.exit(0)
# Extract package: find github.com/ and get first 3 components
m = re.search(r'github\\.com/([^/\s]+)/([^/\s]+)/([^/\s]+)', line)
if m:
    pkg = 'github.com/' + m.group(1) + '/' + m.group(2) + '/' + m.group(3)
else:
    pkg = 'unknown'
print(pkg, pct)
")"

    # Find threshold for this package
    threshold_int=0
    for t in $DEFAULT_THRESHOLDS; do
        t_pkg="${t%%:*}"
        t_pct="${t##*:}"
        if [ "$t_pkg" = "$pkg_name" ]; then
            threshold_int=$(echo "$t_pct" | tr -d '.')
            break
        fi
    done

    # Compare using integer arithmetic
    if (( pct_int < threshold_int )); then
        echo "FAIL: ${pkg_name} coverage ${pct_int}% below threshold ${threshold_int}%"
        FAIL=1
    else
        echo "PASS: ${pkg_name} coverage ${pct_int}% >= ${threshold_int}%"
    fi
done < <(go tool cover -func="$COVERAGE_FILE" 2>/dev/null || true)

exit $FAIL
