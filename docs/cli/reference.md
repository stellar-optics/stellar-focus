# `focus` CLI Reference

`focus` is the command-line companion to `github.com/stellar-optics/stellar-focus`. It captures real Stellar and Soroban data as reviewable golden fixtures, verifies stored fixtures against live or offline sources, lints and formats fixture files, and generates Go assertions, replay tests, and CI workflows.

> [!NOTE]
> The assertion library (`pkg/focus`) never imports the CLI or Cobra. Installing or running `focus` is optional if you only use the Go assertion helpers.

## Contents

- [Installation](#installation)
- [Global Flags](#global-flags)
- [Configuration File & Environment Variables](#configuration-file--environment-variables)
- [Command Overview](#command-overview)
- [Core Commands](#core-commands)
  - [`focus capture`](#focus-capture)
  - [`focus verify`](#focus-verify)
  - [`focus assert`](#focus-assert)
  - [`focus encode`](#focus-encode)
  - [`focus lint`](#focus-lint)
  - [`focus fmt`](#focus-fmt)
  - [`focus golden resolve`](#focus-golden-resolve)
- [Additional Commands](#additional-commands)
  - [`focus refresh`](#focus-refresh)
  - [`focus diff`](#focus-diff)
  - [`focus ledger-key`](#focus-ledger-key)
  - [`focus bundle`](#focus-bundle)
  - [`focus gen`](#focus-gen)
  - [`focus mutate`](#focus-mutate)
  - [`focus migrate`](#focus-migrate)
  - [`focus stats`](#focus-stats)
  - [`focus cache`](#focus-cache)
  - [`focus doctor`](#focus-doctor)
  - [`focus version`](#focus-version)
- [Path Discovery & `.focusignore`](#path-discovery--focusignore)
- [Related Documentation](#related-documentation)

---

## Installation

```sh
go install github.com/stellar-optics/stellar-focus/cmd/focus@latest
```

Prebuilt binaries for Linux, macOS, and Windows (`amd64` and `arm64`) are also published on [GitHub Releases](https://github.com/stellar-optics/stellar-focus/releases).

---

## Global Flags

Every subcommand inherits these persistent root flags. Settings are validated before any network request is made.

| Flag | Short | Type | Default | Env Var | Description |
| --- | --- | --- | --- | --- | --- |
| `--config` | | `string` | *(auto)* | `FOCUS_CONFIG` | Path to a configuration file instead of auto-discovering `.focus.yaml`. An explicit path must exist. |
| `--network` | | `string` | `testnet` | `FOCUS_NETWORK` | Target network: `testnet`, `mainnet`, `futurenet`, or `local` (alias: `standalone`). |
| `--source` | | `string` | `rpc` | `FOCUS_SOURCE` | Capture/verify backend: `rpc` (Soroban RPC) or `horizon` (Horizon REST). Overridden automatically to `file` when `--file-source` is set. |
| `--rpc-url` | | `string` | *(network default)* | `FOCUS_RPC_URL` | Endpoint URL override for the active `--source`. Also accepts YAML key `rpc_url`. |
| `--file-source` | | `string` | `""` | `FOCUS_FILE_SOURCE` | Read XDR dumps from a local directory (or `s3://` / `gs://` URI) instead of the network. |
| `--archive-url` | | `string` | `""` | `FOCUS_ARCHIVE_URL` | Stellar history archive URL to fall back to when the primary source no longer retains a ledger or transaction. |
| `--meta-rpc-url` | | `string` | `""` | `FOCUS_META_RPC_URL` | With `--source horizon`, an RPC endpoint used to fetch `TransactionMeta` (since Horizon no longer returns meta). |
| `--passphrase` | | `string` | *(network default)* | `FOCUS_PASSPHRASE` | Explicit network passphrase for custom/standalone networks or sources that do not report one. |
| `--timeout` | | `duration` | `30s` | `FOCUS_TIMEOUT` | Timeout for a single RPC/HTTP request (must be positive). |
| `--color` | | `string` | `auto` | `FOCUS_COLOR` | Colour policy for diffs and output: `auto`, `always`, or `never`. |
| `--concurrency` | `-j` | `int` | `4` | `FOCUS_CONCURRENCY` | Maximum number of concurrent captures or verification checks (must be `>= 1`). |
| `--no-cache` | | `bool` | `false` | `FOCUS_NO_CACHE` | Disable the remote object cache for `--file-source s3://` and `gs://` reads. |
| `--cache-ttl` | | `duration` | `24h` | `FOCUS_CACHE_TTL` | How long a cached remote object stays fresh (must be `>= 0`). |

---

## Configuration File & Environment Variables

A setting has three spellings — CLI flag, `FOCUS_*` environment variable, and configuration file key — resolved in strict precedence order (highest first):

```text
explicit CLI flag  >  FOCUS_* environment variable  >  config file  >  built-in default
```

### Auto-discovered config files

When `--config` is not passed, `focus` checks the working directory in order and loads the first file found:

1. `.focus.yaml`
2. `.focus.yml`
3. `.focus.json`
4. `.focus.toml`

If none exists, `focus` proceeds with defaults. If `--config <path>` is passed explicitly and the file is missing or unreadable, `focus` exits with status `1`.

### Example `.focus.yaml`

```yaml
# .focus.yaml
network: testnet
source: rpc
rpc-url: https://soroban-testnet.stellar.org
timeout: 45s
color: auto
concurrency: 4

# Capture defaults
out: testdata
prefix: ""
force: false
max-retries: 5
retry-delay: 500ms

# Verify defaults
sim-tolerance: 10
verify-cache: .focus/verify-cache.json

# Encode output file (distinct from capture's --out directory)
# out-file: testdata/manual.golden.json
```

> [!IMPORTANT]
> `focus capture` uses `--out` for a **directory** (config key `out`, env `FOCUS_OUT`), while `focus encode` uses `--out` for a **single file** (config key `out-file`, env `FOCUS_OUT_FILE`). This keeps the two settings from colliding when both are configured.

### Environment variable examples

Every flag key maps to `FOCUS_` plus the uppercase flag name with `-` replaced by `_`:

```sh
# Point a single run at mainnet Horizon with an RPC meta fallback
FOCUS_NETWORK=mainnet \
FOCUS_SOURCE=horizon \
FOCUS_RPC_URL=https://horizon.stellar.org \
FOCUS_META_RPC_URL=https://mainnet.sorobanrpc.com \
  focus capture tx 2b2e276a8f99a2927580eca2c8d665c0adaef9526476f5549269798380a66648 --out testdata/

# Force non-coloured JSON verification in CI with a custom cache path
FOCUS_COLOR=never \
FOCUS_VERIFY_CACHE=.cache/focus-verify.json \
  focus verify testdata/ --format json --drifted-only
```

In addition to `FOCUS_*`, `focus` honours these standard environment variables:

| Variable | Effect |
| --- | --- |
| `NO_COLOR` | When non-empty and `--color auto`, disables ANSI colour output ([no-color.org](https://no-color.org)). |
| `FORCE_COLOR`, `CLICOLOR_FORCE` | When non-empty and `--color auto`, forces ANSI colour output (takes precedence over `NO_COLOR` and non-TTY detection). |
| `TERM=dumb` | Disables ANSI colour output when `--color auto`. |
| `GITHUB_STEP_SUMMARY` | When set, `focus verify` and `focus bundle verify` append a Markdown summary table to this file unless `--no-summary` is passed. |

---

## Command Overview

| Command | Purpose | Network |
| --- | --- | --- |
| `focus capture` | Record transactions, ledger entries, simulations, events, WASM, or ledger headers as golden fixtures | Online (or `--file-source`) |
| `focus verify` | Re-check stored fixtures against live chain state or offline dumps | Online (or `--file-source`) |
| `focus assert` | Interactively generate paste-ready Go `focus.Assert*` calls from XDR or fixtures | Offline |
| `focus encode` | Convert raw base64 or hex XDR into a canonical golden fixture | Offline |
| `focus lint` | Statically validate fixture JSON, schema, base64/XDR decoding, timestamps, and size | Offline |
| `focus fmt` | Reformat golden fixtures in place (or `--check` in CI) | Offline |
| `focus golden resolve` | Interactively accept or reject proposed golden fixture updates | Offline |
| `focus refresh` | Re-render only the `decoded` section of fixtures without touching XDR or provenance | Offline |
| `focus diff` | Semantically compare two fixtures or fixture directories over decoded XDR trees | Offline |
| `focus ledger-key` | Construct base64 `LedgerKey` values (and optionally `--capture` them) | Offline (online with `--capture`) |
| `focus bundle` | Capture and verify multi-transaction fixture bundles atomically | Online (or `--file-source`) |
| `focus gen` | Deterministically generate Go replay tests (`gen test`) or CI workflows (`gen ci`) | Offline |
| `focus mutate` | Generate deterministic corrupted negative fixtures and Go fuzz seeds | Offline |
| `focus migrate` | Upgrade golden fixtures from older format versions to the current version | Offline |
| `focus stats` | Report fixture format, operation, protocol version, and disk usage metrics | Offline |
| `focus cache` | Inspect, prune, or clear `.focus/` local caches and batch checkpoints | Offline |
| `focus doctor` | Validate Go runtime, RPC/Horizon connectivity, cache writability, and companion tools | Online |
| `focus version` | Print focus version, git commit, Go version, and compiled `stellar-xdr-lens` version | Offline |

---

## Core Commands

### `focus capture`

Record real Stellar and Soroban chain data as golden fixture files.

#### Shared `capture` flags

All `focus capture` subcommands accept these persistent flags (and their `FOCUS_*` / `.focus.yaml` equivalents):

| Flag | Short | Type | Default | Env Var | Description |
| --- | --- | --- | --- | --- | --- |
| `--out` | `-o` | `string` | `testdata` | `FOCUS_OUT` | Directory to write fixture files into. |
| `--prefix` | | `string` | `""` | `FOCUS_PREFIX` | Filename prefix prepended to each written fixture (`<prefix>_<name>.golden.json`). |
| `--force` | | `bool` | `false` | `FOCUS_FORCE` | Overwrite existing fixture files instead of failing. |
| `--mask-addresses` | | `bool` | `false` | `FOCUS_MASK_ADDRESSES` | Replace public account addresses, muxed accounts, and signer keys with deterministic mock accounts. Strips tx hash, ledger, and endpoint from provenance unless `--keep-provenance` is set. |
| `--mask-signatures` | | `bool` | `true` | `FOCUS_MASK_SIGNATURES` | With `--mask-addresses`, replace signature bytes with filler of the same length (signature hints are always rewritten). Pass `--mask-signatures=false` to keep raw signatures. |
| `--keep-provenance` | | `bool` | `false` | `FOCUS_KEEP_PROVENANCE` | With `--mask-addresses`, retain transaction hash, ledger, and endpoint in provenance. |
| `--sanitize` | | `bool` | `false` | `FOCUS_SANITIZE` | Enable all redactions (`--mask-memo`, `--scrub-data`, `--scrub-keys`, `--scrub-soroban-strings`, `--scrub-soroban-bytes`). |
| `--mask-memo` | | `bool` | `false` | `FOCUS_MASK_MEMO` | Replace text memos with `[REDACTED_MEMO]`. Alias: `--sanitize-memos`. |
| `--scrub-data` | | `bool` | `false` | `FOCUS_SCRUB_DATA` | Replace account data entry values with `[REDACTED_DATA]`. |
| `--scrub-keys` | | `bool` | `false` | `FOCUS_SCRUB_KEYS` | Replace strings shaped like Stellar secret keys (`S...`) with `[REDACTED_SECRET_KEY]`. |
| `--scrub-soroban-strings` | | `bool` | `false` | `FOCUS_SCRUB_SOROBAN_STRINGS` | Replace Soroban `ScvString` values with deterministic redactions. |
| `--scrub-soroban-bytes` | | `bool` | `false` | `FOCUS_SCRUB_SOROBAN_BYTES` | Replace Soroban `ScvBytes` values with deterministic redactions. |
| `--max-retries` | | `int` | `5` | `FOCUS_MAX_RETRIES` | Maximum HTTP retries on transient status codes (`429`, `502`, `503`, `504`). |
| `--retry-delay` | | `duration` | `500ms` | `FOCUS_RETRY_DELAY` | Base delay before the first HTTP retry (exponential backoff up to `30s`). |
| `--extract-specs` | | `bool` | `false` | `FOCUS_EXTRACT_SPECS` | Dump embedded `ScSpecEntry` contract interfaces as `<tx_hash>.spec.json`. |
| `--keep-endpoint` | | `bool` | `false` | `FOCUS_KEEP_ENDPOINT` | Record the full endpoint URL verbatim instead of redacting credentials (private repos only). |

---

#### `focus capture tx`

Fetch a transaction and write its `TransactionEnvelope`, `TransactionResult`, and `TransactionMeta` as separate golden fixture files.

**Synopsis**

```text
focus capture tx <hash> [flags]
focus capture tx --batch <file|-> [flags]
```

**Subcommand flags**

| Flag | Type | Default | Env Var | Description |
| --- | --- | --- | --- | --- |
| `--ledger` | `uint32` | `0` | | Ledger sequence the transaction closed in (required when falling back to `--archive-url`). |
| `--batch` | `string` | `""` | `FOCUS_BATCH` | File listing transaction hashes (one per line, optional `<prefix> <hash>`, `#` comments ignored, `-` for stdin). Mutually exclusive with `<hash>`. |
| `--resume` | `bool` | `false` | `FOCUS_RESUME` | Resume an interrupted `--batch` capture from its checkpoint under `.focus/`. |
| `--rate` | `duration` | `0s` | `FOCUS_RATE` | Minimum interval between captures in a batch (for rate-limited endpoints). |
| `--min-ops` | `int` | `0` | `FOCUS_MIN_OPS` | Keep only transactions with at least `N` operations. |
| `--only-soroban` | `bool` | `false` | `FOCUS_ONLY_SOROBAN` | Keep only transactions that invoke the Soroban host. |
| `--failed-only` | `bool` | `false` | `FOCUS_FAILED_ONLY` | Keep only transactions whose result is a failure. |

**Shell examples**

Capture a transaction from Soroban RPC (testnet default):

```console
$ focus capture tx 2b2e276a8f99a2927580eca2c8d665c0adaef9526476f5549269798380a66648 \
    --out testdata/ --prefix payment
wrote testdata/payment_envelope.golden.json  (TransactionEnvelope, ledger 3966820)
wrote testdata/payment_result.golden.json  (TransactionResult, ledger 3966820)
wrote testdata/payment_meta.golden.json  (TransactionMeta, ledger 3966820)
```

Capture an older mainnet transaction from Horizon, pulling `TransactionMeta` from Soroban RPC:

```console
$ focus capture tx 2b2e276a8f99a2927580eca2c8d665c0adaef9526476f5549269798380a66648 \
    --network mainnet \
    --source horizon \
    --meta-rpc-url https://mainnet.sorobanrpc.com \
    --out testdata/mainnet/
wrote testdata/mainnet/envelope.golden.json  (TransactionEnvelope, ledger 52104811)
wrote testdata/mainnet/result.golden.json  (TransactionResult, ledger 52104811)
wrote testdata/mainnet/meta.golden.json  (TransactionMeta, ledger 52104811)
```

Capture from a Stellar history archive when RPC no longer retains the ledger:

```sh
focus capture tx 2b2e276a8f99a2927580eca2c8d665c0adaef9526476f5549269798380a66648 \
  --network mainnet \
  --ledger 3966820 \
  --archive-url https://history.stellar.org/prd/core-live/core_live_001 \
  --out testdata/historical/
```

Batch-capture transactions with concurrency and rate limiting:

```console
$ focus capture tx --batch hashes.txt --out testdata/ --concurrency 4 --rate 200ms --only-soroban
[1/2] captured tx 2b2e276a -> testdata/2b2e276a_envelope.golden.json
[2/2] captured tx 3c3f387b -> testdata/failed_payment_3c3f387b_envelope.golden.json

2 transaction(s): 2 captured, 0 not found, 0 failed
```

---

#### `focus capture ledger-entry`

Record a single `LedgerEntry` (including sponsor extension and, for contract data/code, TTL provenance).

**Synopsis**

```text
focus capture ledger-entry <base64-ledger-key> [flags]
```

**Example**

```sh
KEY="$(focus ledger-key contract-data CB6I... counter)"
focus capture ledger-entry "$KEY" --out testdata/
```

---

#### `focus capture simulate`

Run `simulateTransaction` against the live ledger and save the full response (return value, diagnostic events, authorization trees, and `SorobanTransactionData` footprint) to `<out>/<prefix>simulation.json`. A host-rejected simulation is still written to disk before exiting non-zero.

**Synopsis**

```text
focus capture simulate <envelope-xdr> [flags]
```

**Subcommand flags**

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--auth-mode` | `string` | `""` | Simulation auth mode: `enforce`, `record`, or `record_allow_nonroot`. |
| `--instruction-leeway` | `uint64` | `0` | Additional CPU instructions passed in `resourceConfig.instructionLeeway`. |

**Example**

```sh
focus capture simulate "AAAAAgAAAAB..." --auth-mode record --instruction-leeway 1000000 --out testdata/
```

---

#### `focus capture events`

Record Soroban contract events over a ledger range.

**Synopsis**

```text
focus capture events [flags]
```

**Subcommand flags**

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--contract` | `string` | `""` | Contract ID (`C...`) to filter by. |
| `--topic` | `string` | `""` | Comma-separated topic symbol filter (`*` matches any segment, e.g. `transfer,*`). |
| `--from-ledger` | `uint32` | `0` | Start ledger sequence. |
| `--to-ledger` | `uint32` | `0` | End ledger sequence. |
| `--with-tx` | `bool` | `false` | Also capture each matching event's enclosing transaction. |

**Example**

```sh
focus capture events --contract CB6I... --topic 'transfer,*' --from-ledger 1000 --to-ledger 1200 --out testdata/events/
```

---

#### `focus capture wasm`

Fetch a deployed contract's WASM bytecode, verify its SHA-256 against the on-chain code hash, extract its embedded contract specification, and write both the `.wasm` binary and JSON metadata.

**Synopsis**

```text
focus capture wasm <contract-id> [flags]
```

**Example**

```sh
focus capture wasm CB6I... --out testdata/contracts/
```

---

#### `focus capture ledger-header` & `focus capture ledgers`

Record one ledger header (`LedgerHeaderHistoryEntry`) or a consecutive range of ledgers (plus an ordered `ledgers_<from>-<to>.ledgers.json` manifest).

**Synopsis**

```text
focus capture ledger-header [<seq>|latest] [flags]
focus capture ledgers --from <N> --to <M> [flags]
```

**`ledgers` flags**

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--from` | `uint32` | `0` | First ledger sequence in the range (required, `>= 1`). |
| `--to` | `uint32` | `0` | Last ledger sequence in the range, inclusive (required, `>= --from`). |
| `--with-meta` | `bool` | `false` | Also write `ledger_<seq>_meta.golden.json` (`LedgerCloseMeta`) for each ledger. |
| `--rate` | `duration` | `100ms` | Minimum delay between ledger requests. |

**Examples**

```sh
focus capture ledger-header --out testdata/
focus capture ledger-header 1234567 --out testdata/
focus capture ledgers --from 1234560 --to 1234569 --with-meta --rate 250ms --out testdata/ledgers/
```

---

### `focus verify`

Re-fetch stored fixtures from their recorded provenance and report any that have drifted from the chain (or offline dumps).

**Synopsis**

```text
focus verify [paths...] [flags]
```

With no paths, `testdata` is checked.

**Subcommand flags**

| Flag | Type | Default | Env Var | Description |
| --- | --- | --- | --- | --- |
| `--format` | `string` | `text` | | Output format: `text`, `json`, `junit`, `tap`, or `github`. |
| `--output` | `string` | `""` | | Write machine-readable report to this file instead of stdout (requires `--format` other than `text`). |
| `--no-summary` | `bool` | `false` | | Do not append a Markdown summary table to `GITHUB_STEP_SUMMARY`. |
| `--since` | `string` | `""` | `FOCUS_SINCE` | Only check fixtures captured after a relative duration (`48h`) or RFC3339 timestamp (`2026-10-01T00:00:00Z`). |
| `--filter` | `string` | `""` | `FOCUS_FILTER` | Only check fixtures matching a filename glob (`envelope*`, `**/*.golden.json`) or metadata selector (`network:testnet`). |
| `--drifted-only` | `bool` | `false` | `FOCUS_DRIFTED_ONLY` | Only re-check fixtures that previously drifted, errored, or changed on disk since the last cached run (`.focus/verify-cache.json`). |
| `--changed-since` | `string` | `""` | `FOCUS_CHANGED_SINCE` | Only check fixtures modified since a git ref (e.g. `origin/main`, `HEAD~5`). Falls back to full verify with a warning outside a git work tree. |
| `--include-local` | `bool` | `false` | `FOCUS_INCLUDE_LOCAL` | Also verify fixtures captured from ephemeral `local`/Quickstart networks (skipped by default). |
| `--update` | `bool` | `false` | `FOCUS_UPDATE` | Re-capture drifted fixtures from their provenance and rewrite them in place (preserving format, compression, description, and masking). |
| `--dry-run` | `bool` | `false` | `FOCUS_UPDATE_DRY_RUN` | With `--update`, show the decoded diff of what would be rewritten without modifying files. |
| `--sim-tolerance` | `float64` | `10` | `FOCUS_SIM_TOLERANCE` | Allowed simulation resource regression percentage before failing `simulation.json` fixtures. |
| `--update-baseline` | `bool` | `false` | `FOCUS_UPDATE_BASELINE` | Rewrite simulation baseline fixtures after an intended resource change. |

**Shell examples**

Verify fixtures in CI with JSON output and `--drifted-only`:

```console
$ focus verify testdata/ --format json --drifted-only
{
  "total": 3,
  "matched": 1,
  "drifted": 1,
  "skipped": 1,
  "errored": 0,
  "filtered": 0,
  "error": "1 fixture(s) no longer match the chain",
  "results": [
    {
      "path": "testdata/envelope.golden.json",
      "status": "matched",
      "type": "TransactionEnvelope"
    },
    {
      "path": "testdata/result.golden.json",
      "status": "drifted",
      "type": "TransactionResult",
      "diff_count": 1,
      "diff_paths": [
        "V1.Tx.Operations[0].Body.PaymentOp.Amount"
      ],
      "diffs": [
        {
          "path": "V1.Tx.Operations[0].Body.PaymentOp.Amount",
          "op": "modified",
          "before": 1000000000,
          "after": 2000000000
        }
      ]
    },
    {
      "path": "testdata/handwritten.golden.json",
      "status": "skipped",
      "type": "TransactionEnvelope",
      "error": "no capture provenance, so there is nothing to re-fetch"
    }
  ]
}
$ echo $?
2
```

Other common CI invocations:

```sh
# Emit JUnit XML to a file and suppress GitHub step summary
focus verify testdata/ --format junit --output focus-junit.xml --no-summary

# Only check fixtures modified on a PR branch
focus verify testdata/ --changed-since origin/main --format github

# Preview in-place updates for drifted fixtures without writing
focus verify testdata/ --update --dry-run

# Verify completely offline against local XDR dumps
focus verify testdata/ --file-source testdata/dumps/
```

See [Exit Code Specification](exitcodes.md) for the exact `0` / `1` / `2` contract.

---

### `focus assert`

Decode a transaction envelope (and optionally its result and meta) offline, verify candidate assertions against the input, and interactively emit paste-ready Go test code.

**Synopsis**

```text
focus assert [transaction-xdr|fixture] [flags]
```

If no positional argument is given, `focus assert` prompts on stderr to paste base64 XDR (or a fixture path). Interactive prompts go to **stderr** and generated Go code goes to **stdout**, so stdout can be redirected directly into a file.

**Subcommand flags**

| Flag | Short | Type | Default | Description |
| --- | --- | --- | --- | --- |
| `--all` | `-a` | `bool` | `false` | Accept every suggested assertion without prompting. |
| `--var` | | `string` | `tx` | Go identifier used for the transaction envelope in generated code (cannot collide with `result` or `meta` when those flags are set). |
| `--result` | | `string` | `""` | Transaction result as base64 XDR or a fixture path (adds outcome and per-operation result code assertions). |
| `--meta` | | `string` | `""` | Transaction meta as base64 XDR or a fixture path (adds contract events, return value, and balance change assertions). |

**Interactive prompt keys**

| Key | Action |
| --- | --- |
| `y` or `Enter` | Keep the current suggestion |
| `n` | Skip the current suggestion |
| `a` | Keep the current and all remaining suggestions |
| `q` | Stop and print only the suggestions kept so far |
| `Ctrl-D` (EOF) | Keep all remaining suggestions |

**Shell / terminal session example (interactive)**

```console
$ focus assert testdata/payment.envelope.golden.json --var env
TransactionEnvelope (V1): 1 operation (payment), fee 100 stroops
4 suggestion(s) below; generated code goes to stdout.

[1/4] source account
  focus.AssertSourceAccount(t, env, "GCJNH...ZST6")
Keep? [Y/n/a/q]: y

[2/4] fee
  focus.AssertFee(t, env, 100)
Keep? [Y/n/a/q]: y

[3/4] operation types
  focus.AssertOperationTypes(t, env, "payment")
Keep? [Y/n/a/q]: n

[4/4] payment operation 0
  focus.AssertPayment(t, env, 0, "GD5Z...WYXZ", 1000000000, "native")
Keep? [Y/n/a/q]: y

focus.AssertSourceAccount(t, env, "GCJNH...ZST6")
focus.AssertFee(t, env, 100)
focus.AssertPayment(t, env, 0, "GD5Z...WYXZ", 1000000000, "native")
Generated 3 of 4 suggested assertion(s).
```

**Non-interactive example with `--all`, `--result`, and `--meta`**

```sh
focus assert testdata/invoke.envelope.golden.json --all \
  --result testdata/invoke.result.golden.json \
  --meta testdata/invoke.meta.golden.json > assertions.txt
```

```go
focus.AssertSourceAccount(t, tx, "GCJNH...")
focus.AssertFee(t, tx, 58002)
focus.AssertInvokeHostFunctionArgs(t, focus.Operation(t, tx, 0), "CB6I...", "ping", []any{focus.ScVal(t, "GBG3...")})
focus.AssertSorobanResources(t, tx, 543811, 0, 344)
focus.AssertOperationResultCode(t, result, 0, "invoke_host_function_success")
focus.AssertEventEmitted(t, meta, focus.Event{ContractID: "CB6I...", Topics: []any{focus.ScVal(t, "ping")}, Data: focus.ScVal(t, uint64(7))})
```

---

### `focus encode`

Convert a raw base64 or hex XDR payload into a canonical golden fixture completely offline.

**Synopsis**

```text
focus encode [xdr] [flags]
```

If `[xdr]` is omitted, `focus encode` reads the payload from standard input.

**Subcommand flags**

| Flag | Type | Default | Env Var | Config Key | Description |
| --- | --- | --- | --- | --- | --- |
| `--out` | `string` | `""` (stdout) | `FOCUS_OUT_FILE` | `out-file` | Destination fixture file path (format inferred from extension, e.g. `.golden.json`, `.golden.yaml`, `.golden.json.gz`). |
| `--type` | `string` | `""` (auto-detect) | `FOCUS_TYPE` | `type` | Explicit XDR type name (e.g. `TransactionEnvelope`, `TransactionResult`, `TransactionMeta`). Recommended whenever known. |
| `--description` | `string` | `""` | `FOCUS_DESCRIPTION` | `description` | Human-readable note stored in the fixture's `description` field. |

**Shell examples**

```console
$ focus encode "AAAAAgAAAAB..." --type TransactionEnvelope \
    --description "payment from debug log" \
    --out testdata/payment.golden.json
wrote testdata/payment.golden.json  (TransactionEnvelope)

$ cat envelope.xdr | focus encode --type TransactionEnvelope
{
  "format": "focus/v1",
  "type": "TransactionEnvelope",
  "xdr": "AAAAAgAAAAB...",
  "decoded": { ... }
}
```

---

### `focus lint`

Statically validate golden fixtures for corruption without touching the network or running `go test`.

Checks performed:
- Valid JSON/YAML/TOML/text syntax and no unknown fixture fields
- Supported `format` version
- Required `type` and `xdr` fields present
- Valid base64 XDR that decodes as the declared `type` (skipped for `mutated: true` negative fixtures)
- Valid RFC3339 capture timestamps
- Uncompressed file size within `--max-uncompressed`

**Synopsis**

```text
focus lint [paths...] [flags]
```

With no paths, `testdata` is checked.

**Subcommand flags**

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--max-uncompressed` | `string` | `1MB` | Fail uncompressed fixtures larger than this threshold (e.g. `512KB`, `1MB`, `2MB`). |

**Shell example**

```console
$ focus lint testdata/
testdata/envelope.golden.json            ok
testdata/result.golden.json              xdr: does not decode as a TransactionResult: unexpected EOF

2 checked: 1 clean, 1 with problems
$ echo $?
1
```

---

### `focus fmt`

Reformat golden fixture files in place using the canonical serializer for each format (consistent JSON field order and two-space indentation, sorted YAML/text keys, LF line endings, no trailing whitespace). Does not re-decode XDR; use `focus refresh` for that.

**Synopsis**

```text
focus fmt [paths...] [flags]
```

With no paths, `testdata` is formatted.

**Subcommand flags**

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--check` | `bool` | `false` | Write nothing; exit with status `1` if any fixture is not canonically formatted. |

**Shell examples**

```console
$ focus fmt testdata/
testdata/envelope.golden.json            updated
testdata/result.golden.json              unchanged

2 checked: 1 updated, 1 unchanged

$ focus fmt testdata/ --check
testdata/envelope.golden.json            unchanged
testdata/result.golden.json              unchanged

2 checked: 0 would change, 2 unchanged
```

---

### `focus golden resolve`

Interactively review structural diffs between proposed fixture updates and existing golden files, accepting or rejecting each change offline.

**Synopsis**

```text
focus golden resolve --candidate <file-or-dir> [paths...] [flags]
```

With no `[paths...]`, `testdata` is resolved. Candidate files are matched to golden targets by base name (compression suffixes like `.gz` and `.zst` are normalized automatically).

**Subcommand flags**

| Flag | Short | Type | Default | Description |
| --- | --- | --- | --- | --- |
| `--candidate` | `-c` | `string` | `""` | File or directory holding proposed fixture updates (required). |

**Interactive prompt keys:** `[y]es` accept, `[n]o` keep current, `[a]ll` accept remaining, `[q]uit` stop leaving remaining conflicts unresolved.

**Shell example**

```console
$ focus golden resolve --candidate updates/ testdata/

testdata/payment.golden.json
  ~ V1.Tx.Operations[0].Body.PaymentOp.Amount
      - 1000000000 100.0000000 (stroops: 1000000000)
      + 2000000000 200.0000000 (stroops: 2000000000)
  accept? [y]es [n]o [a]ll [q]uit: y
  accepted testdata/payment.golden.json

1 proposed: 1 accepted, 0 rejected, 0 unchanged, 0 skipped, 0 unresolved
```

---

## Additional Commands

### `focus refresh`

Re-render the `decoded` section of stored fixtures from their stored XDR without modifying XDR, type, description, or capture provenance. Useful after upgrading `stellar-xdr-lens`.

```text
focus refresh [paths...] [--dry-run]
```

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--dry-run` | `bool` | `false` | Print line diffs of what would change without writing files. |

```sh
focus refresh testdata/ --dry-run
focus refresh testdata/
```

---

### `focus diff`

Semantically compare two fixture files or two fixture directories over their decoded XDR trees. Exits `0` when equal, `2` when differences are found, and `1` on operational errors.

```text
focus diff <left> <right> [--json] [--ignore-path <substr>...]
```

| Flag | Type | Default | Description |
| --- | --- | --- | --- |
| `--json` | `bool` | `false` | Emit differences as structured JSON instead of text. |
| `--ignore-path` | `[]string` | `nil` | Drop differences whose path contains this substring (repeatable). |

```sh
focus diff testdata/ updates/ --ignore-path Decoded.V1.Tx.SeqNum
focus diff testdata/payment.golden.json updates/payment.golden.json --json
```

---

### `focus ledger-key`

Construct base64 `LedgerKey` strings offline, or immediately capture the entry with `--capture`.

```text
focus ledger-key account <G...> [--capture] [capture-flags]
focus ledger-key trustline <G...> <CODE:ISSUER|native> [--capture] [capture-flags]
focus ledger-key contract-data <C...> [<key-scval-json|symbol>] [--durability persistent|temporary|instance] [--capture] [capture-flags]
focus ledger-key contract-code <wasm-hash-hex> | --wasm <file> [--capture] [capture-flags]
focus ledger-key config-setting <name|id> [--capture] [capture-flags]
focus ledger-key ttl <base64-key> [--capture] [capture-flags]
```

```sh
focus ledger-key trustline GABC... USDC:GA5Z...
focus ledger-key contract-data CABC... '{"vec":[{"symbol":"Balance"},{"address":"GABC..."}]}'
focus ledger-key contract-data CABC... --durability instance
focus ledger-key contract-code --wasm target/contract.wasm
focus ledger-key config-setting state_archival --capture --out testdata/
focus ledger-key ttl "$(focus ledger-key contract-data CABC... counter)"
```

---

### `focus bundle`

Capture and verify coordinated multi-transaction bundles atomically with a `<name>.bundle.json` manifest.

```text
focus bundle capture <name> [hash...] [--from-file <file|->] [--out <dir>] [--description <text>] [--force] [--resume]
focus bundle verify <manifest-or-dir...> [--format text|json|junit|tap|github] [--output <file>] [--no-summary]
```

```sh
focus bundle capture account-flow <setup-hash> <payment-hash> --out testdata/account-flow
focus bundle verify testdata/account-flow/account-flow.bundle.json --format junit --output bundles.xml
```

---

### `focus gen`

Deterministically generate Go replay tests or scheduled GitHub Actions verification workflows. Both subcommands support `--check`, which writes nothing and exits `2` when the target file is missing or stale.

```text
focus gen test [paths...] --package <pkg> --out <file-or-dir> [--require] [--parallel] [--check]
focus gen ci [--provider github] [--schedule <cron>] [--paths <path>...] [--out <file>] [--focus-version <ver>] [--check]
```

```sh
focus gen test testdata/ --package mypkg_test --out replay_test.go --require --parallel
focus gen test testdata/ --package mypkg_test --out replay_test.go --check

focus gen ci --provider github --schedule '0 6 * * 1' --paths testdata/ --network testnet \
  --out .github/workflows/focus-verify.yml
focus gen ci --paths testdata/ --check
```

---

### `focus mutate`

Generate deterministic corrupted negative fixtures (marked `mutated: true`) and optional Go fuzz corpus seeds for testing decoder error handling.

```text
focus mutate <fixture> --out <dir> [--seed N] [--steps K] [--count M] [--strategy <name>] [--fuzz-corpus <dir>] [--force]
```

| Flag | Short | Type | Default | Description |
| --- | --- | --- | --- | --- |
| `--out` | `-o` | `string` | `""` | Output directory for mutated fixtures (required). |
| `--seed` | | `uint64` | `1` | Starting PRNG seed. |
| `--steps` | | `int` | `1` | Corruptions applied per mutant (`>= 1`). |
| `--count` | | `int` | `1` | Number of mutants to generate with consecutive seeds (`>= 1`). |
| `--strategy` | | `string` | `mixed` | Corruption strategy: `mixed`, `bitflip`, `zero`, `ones`, `truncate`, `length`, or `discriminant`. |
| `--fuzz-corpus` | | `string` | `""` | Also write each mutant's raw bytes as a Go fuzz seed in this directory. |
| `--force` | | `bool` | `false` | Overwrite an existing mutant file if its content differs. |

```sh
focus mutate testdata/envelope.golden.json --seed 1 --steps 3 --count 20 \
  --strategy discriminant --out testdata/negative/ --fuzz-corpus testdata/fuzz/FuzzDecode
```

---

### `focus migrate`

Idempotently upgrade golden fixtures from older format versions to the current version.

```text
focus migrate [paths...] [--dry-run]
```

```sh
focus migrate --dry-run testdata/
focus migrate testdata/
```

---

### `focus stats`

Report fixture format breakdown, operation type coverage, protocol version distribution, and disk footprint.

```text
focus stats [paths...] [--format table|json]
```

With no paths, the current directory (`.`) is scanned.

```sh
focus stats testdata/
focus stats --format json testdata/
```

---

### `focus cache`

Inspect, prune, or clear local state under `.focus/` (capture cache, verify cache, and batch checkpoints). All subcommands accept `--format text|json`.

```text
focus cache info [--format text|json]
focus cache prune [--max-age <duration>] [--max-bytes <bytes>] [--format text|json]
focus cache clear [--capture] [--verify] [--checkpoints] [--format text|json]
```

```sh
focus cache info --format json
focus cache prune --max-age 12h --max-bytes 52428800
focus cache clear --verify
```

---

### `focus doctor`

Validate the local environment (Go runtime >= 1.25, Soroban RPC health and network passphrase, Horizon connectivity and protocol version, `.focus/cache` writability, and optional companion tools `lens`, `stellar`, `gh`). Exits `0` if all required checks pass, `1` if any required check fails.

```sh
focus doctor
focus doctor --network mainnet
focus doctor --rpc-url http://localhost:8000/rpc
```

---

### `focus version`

Print the `focus` version, VCS commit, dirty flag, Go toolchain version, and compiled `stellar-xdr-lens` version.

```console
$ focus version
focus v0.2.0 (commit abc123def456, go1.25.3, lens v0.3.0)

$ focus version --json
{
  "version": "v0.2.0",
  "commit": "abc123def456",
  "modified": false,
  "go": "go1.25.3",
  "lens": "v0.3.0"
}
```

---

## Path Discovery & `.focusignore`

Commands that accept `[paths...]` (`verify`, `lint`, `fmt`, `refresh`, `migrate`, `gen test`) accept files, directories, or glob patterns (`**` matches across directories):

```sh
focus verify testdata/
focus lint 'testdata/**/*.golden.json'
```

- Hidden directories (starting with `.`) are skipped automatically.
- Place a `.focusignore` file in the working directory to exclude scratch or benchmark fixtures:

```gitignore
# .focusignore
bench
scratch/**
```

---

## Related Documentation

- [CLI Exit Code Specification](exitcodes.md)
- [Golden Fixtures & CI Integration Guide](../golden_fixtures_guide.md)
- [CI/CD Integration Playbook](../ci/integration_playbook.md)
- [Offline Fixture Encoding Guide](../guides/offline_fixture_encoding.md)
- [Security and Data Sanitization Guide](../security/sanitization.md)
- [Multi-Transaction Bundles Guide](../guides/multi_transaction_bundles.md)
