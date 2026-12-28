# `focus` CLI Exit Code Specification

The `focus` CLI separates **operational failures** from **detected drift/staleness** so CI pipelines and shell scripts can retry or alert on infrastructure errors differently from legitimate chain or fixture changes.

## Exit Code Contract

| Code | Go Constant | Meaning | Typical Causes |
| --- | --- | --- | --- |
| `0` | `cli.ExitSuccess` | **Success** | Command completed cleanly; all checks passed and no drift or staleness was found. |
| `1` | `cli.ExitFailure` | **Operational error** | Invalid flags, environment variables, or config file (`cli.ErrUsage`); missing/unreadable files; invalid XDR; unreachable RPC/Horizon/archive endpoint; failed `lint`, `fmt --check`, or `doctor` check; or a fixture that could not be verified at all. |
| `2` | `cli.ExitDrift` | **Drift / difference detected** | Check completed successfully and found at least one drifted fixture (`verify`, `bundle verify`), at least one unignored semantic difference (`diff`), or a missing/stale generated file (`gen test --check`, `gen ci --check`). |

---

## Precedence & Special Rules

### 1. Operational errors take precedence over drift

In `focus verify` and `focus bundle verify`, if a single run encounters **both** errored fixtures (`errored > 0`, e.g. unreadable file or RPC outage) and drifted fixtures (`drifted > 0`), the command exits with **`1` (`ExitFailure`)**, not `2`.

This guarantees that an incomplete or broken verification run is never misclassified as a clean drift report.

### 2. Exit codes are identical across all output formats

Whether you run `focus verify` (or `focus bundle verify`) with `--format text`, `--format json`, `--format junit`, `--format tap`, or `--format github`, the process exit code follows the exact same `0` / `1` / `2` contract. Pipelines can branch on `$?` and parse the structured report for details.

### 3. `focus verify --update` and `--dry-run`

- **`focus verify --update`**: Every drifted fixture that is successfully re-captured and rewritten no longer counts as remaining drift. If all drifted fixtures are updated and `errored == 0`, the command exits **`0`**. If any fixture could not be updated (or refused due to missing provenance / network mismatch) and remains drifted, it exits **`2`** (or **`1`** if an error occurred).
- **`focus verify --update --dry-run`**: Nothing is written to disk, so drifted fixtures still count as remaining drift and the command exits **`2`**.

### 4. Skipped and filtered fixtures do not cause non-zero exits

In `focus verify`, fixtures that are `skipped` (hand-written, `--sanitize`, `--mask-addresses`, `focus mutate`, or local Quickstart without `--include-local`) or `filtered` (excluded by `--since`, `--filter`, `--changed-since`, or `--drifted-only`) do not trigger exit code `1` or `2`. If all checked fixtures match, the exit code is **`0`**.

---

## Per-Command Exit Code Matrix

| Command | `0` (Success) | `1` (Failure) | `2` (Drift / Diff) |
| --- | --- | --- | --- |
| `focus verify` | All checked fixtures match (or all drifted fixtures rewritten by `--update`) | Usage/config error, no fixtures found, or any fixture `errored` | One or more fixtures `drifted` (and `errored == 0`) |
| `focus bundle verify` | All bundle members match | Usage/config error, missing manifest/member, or any member `errored` | One or more members `drifted` (and `errored == 0`) |
| `focus diff` | No unignored semantic differences | Usage error or unreadable/invalid fixture | One or more fixtures added, removed, or changed |
| `focus gen test --check` | Generated test file is up to date | Usage error or unreadable fixture | Target file is missing or stale |
| `focus gen ci --check` | Generated workflow file is up to date | Usage error or I/O failure | Target file is missing or stale |
| `focus lint` | All fixtures clean | Usage error, no fixtures found, or any fixture has problems / exceeds `--max-uncompressed` | *Not used* |
| `focus fmt --check` | All fixtures canonically formatted | Usage error, no fixtures found, unreadable fixture, or any fixture needs formatting | *Not used* |
| `focus doctor` | All required environment checks pass | Usage error or one or more required checks fail | *Not used* |
| `focus capture *` | Fixtures written (or skipped by capture filters) | Usage/config error, network/RPC failure, host-rejected `simulate`, hash mismatch, or file exists without `--force` | *Not used* |
| `focus encode` | Fixture encoded and written/printed | Usage error, invalid base64/hex/XDR, or write error | *Not used* |
| `focus assert` | Suggestions generated | Invalid `--var`, invalid XDR/fixture, or I/O error | *Not used* |
| `focus golden resolve` | All proposed fixtures processed | Missing `--candidate`, unreadable/invalid fixture, or write failure | *Not used* |
| `focus refresh`, `focus migrate`, `focus mutate`, `focus bundle capture`, `focus ledger-key`, `focus stats`, `focus cache *`, `focus version` | Completed cleanly | Usage error or operational/I/O error | *Not used* |

---

## Handling Exit Codes in Shell & CI

### POSIX Shell (`sh` / `bash`)

```sh
#!/usr/bin/env bash
set -uo pipefail

focus verify testdata/ --format json --output verify-report.json
status=$?

case "$status" in
  0)
    echo "All fixtures match chain state."
    ;;
  2)
    echo "Drift detected! Inspect verify-report.json or run 'focus verify testdata/ --update --dry-run'."
    exit 2
    ;;
  1)
    echo "Verification failed due to an operational/network error (retryable)."
    exit 1
    ;;
  *)
    echo "Unexpected exit status: $status"
    exit "$status"
    ;;
esac
```

### GitHub Actions (distinguishing drift from RPC outages)

```yaml
- name: Verify golden fixtures
  id: verify
  shell: bash
  run: |
    set +e
    focus verify testdata/ --format json --output verify-report.json
    code=$?
    echo "exit_code=$code" >> "$GITHUB_OUTPUT"
    if [ "$code" -eq 1 ]; then
      echo "::error::focus verify encountered an operational or network error (exit 1)"
      exit 1
    fi
    if [ "$code" -eq 2 ]; then
      echo "::warning::Golden fixture drift detected (exit 2)"
      exit 2
    fi
```

### Checking generated files and formatting in CI

```sh
# Fails with exit 1 if any fixture is corrupt or unformatted
focus lint testdata/
focus fmt testdata/ --check

# Fails with exit 2 if generated replay tests or CI workflows are stale
focus gen test testdata/ --package mypkg_test --out replay_test.go --check
focus gen ci --paths testdata/ --out .github/workflows/focus-verify.yml --check
```

---

## Go Error Classification (Contributors)

In `internal/cli/exitcodes.go`, errors are mapped to exit codes via `cli.ExitCode(err)`:

- `nil` → `(ExitSuccess, false)` (`0`)
- Wrapped `*exitError` (created by `driftErrorf`, `usageErrorf`, `failureErrorf`) → `(coded.code, true)`
- Any other `error` → `(ExitFailure, true)` (`1`)

Sentinel helpers allow callers and tests to classify errors without string matching:

- `cli.IsDrift(err)` checks `errors.Is(err, cli.ErrDrift)` (exit code `2`)
- `cli.IsUsage(err)` checks `errors.Is(err, cli.ErrUsage)` (exit code `1`)

---

## Related Documentation

- [`focus` CLI Command Reference](reference.md)
- [CI/CD Integration Playbook](../ci/integration_playbook.md)
- [Golden Fixtures & CI Integration Guide](../golden_fixtures_guide.md)
