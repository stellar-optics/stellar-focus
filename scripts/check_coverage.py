#!/usr/bin/env python3
"""Check per-package coverage against thresholds in coverage_thresholds.txt.

Reads coverage produced by `go tool cover -func=coverage.out`, averages the
function percentages for each configured package, prints a table, and fails
with exit code 1 when a package is below its threshold. When
GITHUB_STEP_SUMMARY is set, appends a Markdown table to the step summary.
"""
import os
import re
import subprocess
import sys
from collections import defaultdict
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
THRESHOLDS_FILE = ROOT / "coverage_thresholds.txt"
COVERAGE_FILE = ROOT / os.environ.get("COVERAGE_FILE", "coverage.out")

DEFAULTS = {
    "github.com/stellar-optics/stellar-focus/pkg/focus": 85.0,
    "github.com/stellar-optics/stellar-focus/pkg/golden": 85.0,
    "github.com/stellar-optics/stellar-focus/pkg/capture": 75.0,
    "github.com/stellar-optics/stellar-focus/internal/cli": 70.0,
}


def load_thresholds():
    thresholds = dict(DEFAULTS)
    if THRESHOLDS_FILE.exists():
        parsed = {}
        for raw in THRESHOLDS_FILE.read_text().splitlines():
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            if ":" not in line:
                continue
            pkg, value = line.rsplit(":", 1)
            try:
                parsed[pkg.strip()] = float(value.strip().rstrip("%"))
            except ValueError:
                continue
        if parsed:
            thresholds = parsed
    return thresholds


def read_coverage():
    result = subprocess.run(
        ["go", "tool", "cover", "-func=" + str(COVERAGE_FILE)],
        cwd=str(ROOT),
        capture_output=True,
        text=True,
    )
    if result.returncode != 0:
        sys.stderr.write(result.stderr)
        raise SystemExit("go tool cover failed; run the tests with -coverprofile=coverage.out first")

    # package -> [percentages]
    per_package = defaultdict(list)
    line_re = re.compile(r"\S+:\d+:\s+\S+\s+([0-9.]+)%")
    for line in result.stdout.splitlines():
        if line.startswith("mode:") or line.startswith("total:") or not line.strip():
            continue
        m = line_re.search(line)
        if not m:
            continue
        prefix = line.split(":", 1)[0]
        try:
            pct = float(m.group(1))
        except ValueError:
            continue
        per_package[prefix].append(pct)
    return per_package


def package_coverage(per_package, thresholds):
    """Compute average coverage for each threshold package."""
    results = {}
    for pkg in thresholds:
        values = []
        for file_prefix, pcts in per_package.items():
            if file_prefix == pkg or file_prefix.startswith(pkg + "/"):
                values.extend(pcts)
        results[pkg] = sum(values) / len(values) if values else 0.0
    return results


def short_name(pkg):
    return pkg.split("github.com/stellar-optics/")[-1]


def main():
    thresholds = load_thresholds()
    per_package = read_coverage()
    results = package_coverage(per_package, thresholds)

    rows = []
    failed = False
    for pkg in sorted(thresholds):
        got = results[pkg]
        want = thresholds[pkg]
        ok = got >= want
        if not ok:
            failed = True
        rows.append((short_name(pkg), got, want, ok))

    print("Checking coverage thresholds...")
    print("----------------------------------------")
    for name, got, want, ok in rows:
        status = "PASS" if ok else "FAIL"
        print(f"{status}: {name} coverage {got:.1f}% (threshold {want:.1f}%)")
        summary = os.environ.get("GITHUB_STEP_SUMMARY")
        if summary:
            pass

    summary_path = os.environ.get("GITHUB_STEP_SUMMARY")
    if summary_path:
        with open(summary_path, "a", encoding="utf-8") as fh:
            fh.write("\n### Coverage floor\n\n")
            fh.write("| Package | Coverage | Threshold | Status |\n")
            fh.write("|---|---:|---:|---|\n")
            for name, got, want, ok in rows:
                fh.write(f"| {name} | {got:.1f}% | {want:.1f}% | {'pass' if ok else 'fail'} |\n")

    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
