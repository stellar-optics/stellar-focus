# Golden Fixtures Guide & CI Integration

This guide provides a comprehensive tutorial for managing golden test fixtures with `stellar-focus`, recording updates, resolving drift interactively, and integrating verification into GitHub Actions CI workflows.

---

## What Are Golden Fixtures?

In blockchain testing, transactions and ledger states are complex trees of nested XDR structures. Traditional assertion suites either hardcode brittle base64 strings or construct enormous in-memory structs.

`pkg/golden` stores the source of truth as readable JSON fixtures rather than opaque base64 blobs. Each fixture contains the base64 XDR alongside its decoded representation:

```mermaid
flowchart LR
    XDR["XDR Base64<br/>(Source of Truth)"] --> Fixture["Golden Fixture<br/>(.golden.json / .golden.json.gz)"]
    Decoded["Decoded Tree<br/>(Lens JSON)"] --> Fixture
    Fixture --> PR["Pull Request Review<br/>(Clear, readable diffs)"]
    Fixture --> Test["go test<br/>(Byte & Structural equality)"]
```

When a fixture changes, the pull-request diff shows the exact fields that changed (amounts, sequence numbers, memo values) rather than a meaningless replacement of base64 hashes.

---

## Anatomy of a Golden Fixture

Golden fixtures follow the `focus/v1` format schema ([`pkg/golden/fixture.schema.json`](../pkg/golden/fixture.schema.json)):

```json
{
  "format": "focus/v1",
  "type": "TransactionEnvelope",
  "description": "Payment of 100 XLM to test destination",
  "xdr": "AAAAAgAAAACS05bpJAmO8a9VODCyfbOCmh2YkUIwQLxzJkMlvAwp/AAAAGQAAAAAAAAAbwAAAAAAAAAAAAAAAQAAAAAAAAABAAAAAB4f...",
  "captured": {
    "network": "testnet",
    "networkPassphrase": "Test SDF Network ; September 2015",
    "ledger": 1234567,
    "txHash": "a1b2c3d4...",
    "at": "2026-11-21T12:00:00Z"
  },
  "decoded": {
    "v1": {
      "tx": {
        "fee": 100,
        "operations": [
          {
            "body": {
              "type": "Payment",
              "paymentOp": {
                "amount": 1000000000,
                "asset": "native",
                "destination": "GAPB7…WYXZ"
              }
            }
          }
        ]
      }
    }
  }
}
```

### Key Fields:
- **`format`**: Identifies layout version (`focus/v1`).
- **`type`**: The XDR struct type (`TransactionEnvelope`, `TransactionMeta`, `LedgerKey`, etc.).
- **`xdr`**: The base64-encoded binary payload. This is the **authoritative source of truth**.
- **`captured`** *(optional)*: Provenance metadata indicating when and where this fixture was captured from live networks.
- **`decoded`**: The human-readable lens tree, included so reviewers can see changes in pull requests.

---

## Writing Golden Tests

### 1. Single Fixture Assertion: `golden.Assert`

To test a single value against a golden fixture:

```go
package mytests

import (
    "testing"

    "github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestPaymentEnvelope(t *testing.T) {
    g := golden.New(t, golden.WithDir("testdata"))

    // got is whatever your generator or system under test produced
    gotEnvelope := BuildTestPayment()

    // Compares against testdata/TestPaymentEnvelope.golden.json
    g.Assert(t.Name(), gotEnvelope)
}
```

If the golden file does not exist, `g.Assert` fails and names the command that records it: `go test ./... -focus.update`.

### 2. Table-Driven Fixture Assertion: `golden.AssertAll`

When testing a suite of variants or protocol edge cases:

```go
func TestTransactionVariants(t *testing.T) {
    g := golden.New(t, golden.WithDir("testdata/variants"))

    cases := []golden.Case{
        {
            Name:        "simple_payment",
            Value:       buildPaymentOp(),
            Description: "Standard native payment",
        },
        {
            Name:        "fee_bump",
            Value:       buildFeeBumpTx(),
            Description: "Fee bump transaction with inner failure",
        },
    }

    g.AssertAll(cases)
}
```

---

## Using a Fixture as an Assertion Input: `golden.Value`

A captured fixture is also the input to an assertion. `golden.Value` loads it
and returns the payload, so no project needs its own loader:

```go
func TestRestoreEmitsEvent(t *testing.T) {
    meta := golden.Value(t, "testdata/restore.meta.golden.json")
    focus.AssertEventEmitted(t, meta, focus.Event{Topics: []any{"restore"}})
}
```

It reads every fixture format — JSON, YAML, text, TOML, compact — plain or
`.gz`/`.zst` compressed. The payload is decoded as the type the fixture
records and returned as a `*lens.Value`, so an assertion never has to guess
the type of a short or ambiguous payload. A missing file, or an XDR that does
not decode as its recorded type, fails the test with `t.Fatalf` naming the
path.

For a table test over a directory, `golden.Fixtures` returns every matching
fixture keyed by its name (its path relative to the directory, without
suffixes):

```go
func TestEveryResultSucceeded(t *testing.T) {
    for name, result := range golden.Fixtures(t, "testdata", "*.result.golden.json") {
        t.Run(name, func(t *testing.T) {
            focus.AssertSucceeded(t, result)
        })
    }
}
```

The pattern is matched against the file name with `filepath.Match`; an empty
pattern matches every fixture. A directory with no match fails the test rather
than producing a table that checks nothing.

When the code under test wants the fixture itself — its description, its
provenance, or the SDK type — use `golden.Load` instead.

---

## Updating Fixtures with `-focus.update`

When your code changes intentionally and golden files need updating, pass `-focus.update`:

```sh
go test ./... -focus.update
```

The flag is namespaced with `-focus.` to prevent collisions with other test flags.

### Updating only selected fixtures

Use `-focus.update.run=<regexp>` (or the `FOCUS_UPDATE_RUN` environment
variable) to limit updates to fixtures whose name or path matches the
expression. This is useful for table-driven suites where one test holds many
rows:

```sh
go test ./... -focus.update -focus.update.run='^extend_ttl$'
FOCUS_UPDATE_RUN='^extend_ttl$' go test ./... -focus.update
```

Non-matching fixtures still fail normally, and the failure message prints the
specific command to update that fixture. At the end of a test, each rewritten
fixture is reported on stderr as `golden: rewrote <path>`. The same
`FOCUS_UPDATE_RUN` filter applies to snapshot updates through
`FOCUS_UPDATE_SNAPSHOTS=1`.

When run with `-focus.update`:
1. Re-encodes the new actual value to canonical XDR.
2. Re-generates the decoded lens tree.
3. Updates the on-disk `.golden.json` file.
4. Preserves provenance metadata (`captured`) if present.

---

## Generating Replay Tests with `focus gen test`

A captured fixture can also become a standalone Go test. `focus gen test`
writes one table-driven test that loads every fixture and checks it against
the payload that was captured, and for a transaction envelope also asserts
its operation types:

```sh
focus capture tx 2b2e276a… --out testdata/
focus gen test testdata/ --package mypkg_test --out replay_test.go
```

| Flag | Meaning |
|---|---|
| `--package` | Package clause of the generated file (required) |
| `--out` | The `_test.go` file to write, or a directory to write `focus_replay_test.go` into (required) |
| `--require` | Make each check fatal, through `pkg/focus/require` |
| `--parallel` | Run the test and each fixture with `t.Parallel()` |
| `--check` | Write nothing; exit with status 2 if the file is missing or stale |

Fixture paths in the generated file are relative to its directory. The output
is gofmt-clean and deterministic — the same fixtures and flags always produce
byte-identical source — and the header names the command and focus version
that produced it, so regenerating is a copy-paste. Negative fixtures written
by `focus mutate` are left out, since they are corrupt on purpose.

Run it with `--check` in CI to catch a replay test that no longer matches the
fixtures beside it, just as `focus fmt --check` catches unformatted fixtures.

---

## Interactive Drift Resolution with `focus golden resolve`

When updating multiple fixtures, reviewing proposed changes one by one prevents accidental test corruption.

Use the `focus golden resolve` command:

```sh
# Record proposed changes to an update staging directory
go test ./... -focus.update -output-dir updates/

# Interactively inspect diffs and accept/reject changes
focus golden resolve --candidate updates/ testdata/
```

### Interactive Actions:
- **`[y] accept`**: Overwrites the stored golden file with the proposed fixture.
- **`[n] reject`**: Keeps the current golden file and discards the proposal.
- **`[a] accept all`**: Accepts this and all remaining candidate fixtures.
- **`[q] quit`**: Aborts resolution, leaving remaining fixtures untouched.

---

## Semantic Comparison with `focus diff`

`focus diff` compares two fixtures, or two directories of them, over their
*decoded* XDR trees rather than the raw file bytes, so a reviewer sees only
the fields that actually changed instead of every formatting or field-order
difference a re-capture can introduce:

```sh
focus diff testdata/payment.golden.json updates/payment.golden.json
focus diff testdata/ updates/               # directories, matched by file name
focus diff testdata/ updates/ --json        # structured output for tooling
focus diff testdata/ updates/ --ignore-path Decoded.V1.Tx.SeqNum
```

`--ignore-path` may be repeated; a difference is dropped when its path
contains any of the given substrings, which is the way to silence a
volatile field (a timestamp, a sequence number) that changes on every
capture without it ever meaning anything to review. Exit code `0` means no
unignored differences, `2` means at least one was found — the same
convention `focus verify` uses — so the command can gate CI, and `1` means
the command itself failed (an unreadable path, for instance).

---

## Format Versioning and `focus migrate`

Every golden fixture carries a `format` field (`golden.FormatVersion`,
currently `focus/v1`) identifying its on-disk layout. A reader accepts the
current version and exactly one version back (N-1) — today that is the
implicit version a fixture written before the `format` field existed
carries, which unmarshals as an empty string — logging a warning rather than
failing. Anything older than that is rejected with an error pointing here.

Run `focus migrate` to clear the warning, or to recover a fixture that is
too old to read at all:

```sh
focus migrate testdata/          # upgrade every fixture under testdata/
focus migrate --dry-run testdata/  # report what would change; write nothing
```

Migrating is idempotent — a fixture already at the current version is left
untouched — so it is always safe to run over a directory where only some
fixtures are stale, and safe to run twice.

See `pkg/golden/versioning.go` for the migration registry: each future
format change registers one `Migration` there, and the reader's N-1 window,
`focus migrate` and this guide all follow from that one registration.

---

## Compression (`.golden.json.gz` / `.golden.json.zst`) & Schema Validation

### Compressed Fixtures
For large transaction streams or Soroban contract states with thousands of events, fixtures can be compressed with gzip or zstd:

- Name your fixture with a `.golden.json.gz` suffix for gzip, or `.golden.json.zst` for zstd.
- `pkg/golden` transparently decompresses on read and compresses on write; detection is by magic bytes, so a renamed fixture still loads.
- Assertions find a compressed fixture under its usual name, so compressing a repository's fixtures needs no test changes.
- Compression is deterministic: the same content always produces the same bytes, so a re-record does not churn.
- Normalizes CRLF and LF across Windows, macOS, and Linux to maintain byte-identical results.

#### Automatic compression of large fixtures

Pass `golden.WithAutoCompress(thresholdBytes, codec)` when constructing a
suite to write fixtures larger than the threshold in compressed form and remove
a stale uncompressed sibling. The default is off. A threshold around 1 MiB is
a good default for most repositories, and `golden.AutoCompressZstd` is the
recommended codec for large XDR-heavy JSON:

```go
g := golden.New(t,
	golden.WithAutoCompress(1<<20, golden.AutoCompressZstd),
)
```

Lookups find either form, so fixtures can be compressed over time without
changing assertions. `focus lint --max-uncompressed 1MB` warns about
uncompressed fixtures above the threshold. Compression is deterministic, so
re-recording an unchanged fixture produces identical bytes.

### Schema Validation
Ensure all stored fixtures adhere to the specification:

```sh
focus golden lint testdata/
```

This validates every fixture against [`pkg/golden/fixture.schema.json`](../pkg/golden/fixture.schema.json), catching malformed types or missing fields before committing.

---

## CI Integration with GitHub Actions

Run fixture validation in CI to catch unexpected protocol changes or serializer regressions.

### GitHub Actions Workflow:

```yaml
name: Golden Fixture Verification

on:
  push:
    branches: [main]
  pull_request:

jobs:
  verify-fixtures:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4

      - name: Set up Go
        uses: actions/setup-go@v5
        with:
          go-version: '1.25'

      - name: Verify Golden Fixtures
        run: |
          go test -race ./...

      - name: Install focus CLI
        run: go install github.com/stellar-optics/stellar-focus/cmd/focus@latest

      - name: Verify Live Fixture Drift
        run: |
          focus verify testdata/ --drifted-only
```

### Why `--drifted-only`?
- Caches verification state in `.focus/verify-cache.json`.
- In recurring CI cron jobs or PR checks, `--drifted-only` re-checks only the fixtures that previously experienced drift on live RPC nodes, keeping CI fast and within API rate limits.
