#!/usr/bin/env python3
"""Check per-package coverage against minimum thresholds."""
import subprocess
import sys
import re

def get_coverage():
    """Run go tool cover and return dict of {package_import_path: percentage}."""
    result = subprocess.run(
        ["go", "tool", "cover", "-func", "coverage.out"],
        capture_output=True, text=True
    )
    coverage = {}
    for line in result.stdout.splitlines():
        # Skip header/total lines
        if line.startswith("mode:") or line.startswith("total:"):
            continue
        if not line.strip():
            continue
        # Extract percentage (last field after space, remove %)
        parts = line.rsplit(" ", 1)
        if len(parts) < 2:
            continue
        pct_str = parts[1].rstrip("%")
        try:
            pct = float(pct_str)
        except ValueError:
            continue
        # Extract package import path
        # Format: github.com/stellar-optics/stellar-focus/internal/cli/batch.go:68: report 100.0%
        # We want: github.com/stellar-optics/stellar-focus/internal (first 3 components after github.com/)
        m = re.search(r"github\.com/([^/\s]+)/([^/\s]+)/([^/\s]+)", line)
        if m:
            # Build import path from first 3 components
            import_path = f"github.com/{m.group(1)}/{m.group(2)}/{m.group(3)}"
            coverage[import_path] = pct
        else:
            # fallback - try to get any github.com path
            m2 = re.search(r"github\.com/([^/\s]+)", line)
            if m2:
                coverage[m2.group(1)] = pct
            else:
                coverage["unknown"] = pct
    return coverage

def get_thresholds():
    """Read thresholds from coverage_thresholds.txt, fall back to defaults."""
    defaults = {
        "github.com/stellar-optics/stellar-focus/pkg/focus": 85,
        "github.com/stellar-optics/stellar-focus/pkg/golden": 85,
        "github.com/stellar-optics/stellar-focus/pkg/capture": 75,
        "github.com/stellar-optics/stellar-focus/internal/cli": 70,
    }
    
    try:
        with open("coverage_thresholds.txt") as f:
            for line in f:
                line = line.strip()
                if not line or line.startswith("#"):
                    continue
                if ":" in line:
                    pkg, pct = line.split(":", 1)
                    defaults[pkg.strip()] = float(pct.strip())
    except FileNotFoundError:
        pass
    
    return defaults

def main():
    coverage = get_coverage()
    thresholds = get_thresholds()
    
    print("Checking coverage thresholds...")
    print("----------------------------------------")
    
    fail = False
    # Check packages that have coverage data
    for pkg, pct in sorted(coverage.items()):
        # Find matching threshold by checking if threshold key is a prefix
        # e.g. "github.com/stellar-optics/stellar-focus/pkg/focus" matches 
        # "github.com/stellar-optics/stellar-focus/pkg/focus" exactly or as prefix
        threshold = 0
        for tpkg, tthreshold in thresholds.items():
            # Match exact or if coverage pkg starts with threshold pkg + "/"
            if pkg == tpkg or pkg.startswith(tpkg + "/"):
                threshold = tthreshold
                break
        status = "PASS" if pct >= threshold else "FAIL"
        if status == "FAIL":
            fail = True
        print(f"{status}: {pkg} coverage {pct:.1f}% >= {threshold}%")
    
    # Check thresholds that have no coverage data
    print()
    for pkg in sorted(thresholds.keys()):
        if pkg not in coverage:
            print(f"INFO: {pkg} has threshold {thresholds[pkg]}% but no coverage data")
    
    if fail:
        print("\n❌ Some packages below coverage threshold")
        sys.exit(1)
    else:
        print("\n✅ All packages meet coverage thresholds")
        sys.exit(0)

if __name__ == "__main__":
    main()
