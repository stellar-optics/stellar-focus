#!/usr/bin/env bash
# Compare two benchmark runs with benchstat, post the comparison to the
# GitHub step summary, and fail on >25% regressions of the curated subset.
#
# Usage: scripts/bench-compare.sh <base.txt> <pr.txt>
set -euo pipefail

if [ "$#" -ne 2 ]; then
  echo "usage: $0 <base.txt> <pr.txt>" >&2
  exit 2
fi

base="$1"
pr="$2"
summary="${GITHUB_STEP_SUMMARY:-/dev/null}"

if ! command -v benchstat >/dev/null 2>&1; then
  echo "benchstat is not on PATH; install it with:" >&2
  echo "  go install golang.org/x/perf/cmd/benchstat@latest" >&2
  exit 1
fi

compare="$(benchstat "$base" "$pr")"
{
  echo "### Benchmarks"
  echo '```'
  printf '%s\n' "$compare"
  echo '```'
} >> "$summary"

# The curated subset is the handful of benchmarks a user feels directly.
# Everything else is reported for information but does not fail the build.
curated="BenchmarkAssertEnvelopeEqual_Match BenchmarkAssertEnvelopeEqual_Mismatch BenchmarkIgnorePaths_Filter BenchmarkGolden_Assert BenchmarkGolden_Load BenchmarkGolden_Save"

if ! regressions="$(printf '%s\n' "$compare" | awk -v list="$curated" '
  BEGIN { n = split(list, names, " "); for (i = 1; i <= n; i++) wanted[names[i]] = 1 }
  /^Benchmark/ {
    b = $1
    sub(/-[0-9]+$/, "", b)
    if (!(b in wanted)) next
    for (i = 2; i <= NF; i++) {
      if ($i ~ /^\+[0-9.]+%$/) {
        v = $i
        sub(/^\+/, "", v)
        sub(/%$/, "", v)
        if (v + 0 > 25) {
          print b ": " $0
          bad = 1
        }
      }
    }
  }
  END { exit bad ? 1 : 0 }
')"; then
  {
    echo "### Benchmark regressions over 25%"
    echo '```'
    printf '%s\n' "$regressions"
    echo '```'
  } >> "$summary"
  echo "benchmarks regressed by more than 25%:" >&2
  printf '%s\n' "$regressions" >&2
  exit 1
fi
