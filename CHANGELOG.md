# Changelog

All notable changes to stellar-focus are recorded in this file.

The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/)
and the project adheres to [Semantic Versioning](https://semver.org/).

## [Unreleased] - v0.2.0

### Breaking

- `focus verify` now exits with status 2 when a fixture drifted, 1 when a
  fixture could not be checked, and 0 when every checked fixture matches. The
  exit status is the same in every output format.
- Public assertion and fixture APIs gained options and new parameters as the
  library matured; check the migration notes for the functions you use.

### Removed

These symbols were exported by accident and had no use outside the
repository's own tests. The list comes from comparing `go doc -short` for
each package against the previous release.

- `pkg/focus`: `CoerceForBenchmark`, `LensDecodeForBenchmark` and
  `LensDiffForBenchmark` (benchmark-only hooks that leaked lens types into the
  API), and `ClearLedgerKeyCache` and `LedgerKeyCacheLen` (controls for an
  internal cache). The package's own benchmarks now reach them through
  `export_test.go`, which is compiled only with the tests. (#433)
- `pkg/focus/require`: `Audit`, `FuncSig`, `ExpectedRequireName`,
  `FocusAssertionsIn`, `WrappersIn`, `MissingMirrors` and `ExtraMirrors`. The
  parity audit moved to `internal/audit`, so importing `require` no longer
  compiles `go/ast`, `go/parser` and `go/token` into your test binary. (#434)
- `pkg/capture`: `ContractWASMSpecExtractionMarker`, an unused constant built
  only for `GOARCH=wasm`. (#445)
- `cmd/focus`: the unused `AddExtractSpecsFlag` helper. `--extract-specs` is
  declared once, with the help text `focus capture tx --help` shows. (#445)

### Added

- Golden fixtures in JSON, YAML, TOML and text, plus transparent gzip and
  zstd compression.
- `focus verify` with JSON, JUnit and TAP output, `--since`, `--filter` and
  `--drifted-only` narrowing, and an archive fallback for old transactions.
- `focus lint`, `focus refresh`, `focus encode`, `focus key`, `focus assert`
  and `focus doctor` commands.
- Capture sources for Soroban RPC, Horizon, history archives and file dumps,
  with retries, rate limiting and an on-disk cache.
- Capture bundles, simulation, ledger-header capture, contract WASM capture and
  contract spec extraction.
- Anonymization and sanitization of captured records before they become
  fixtures.
- Assertions for envelopes, operations, Soroban events and resources,
  claimable balances, liquidity pools, DEX offers, sponsorship, clawbacks,
  inflation, account data, signers, memos and more.
- Golden snapshot assertions, template interpolation and noise suppression.
- Library benchmarks and the initial TypeScript lifecycle example.
- `focus version` reports a real version when the binary was not built with
  `-ldflags -X`: the module version from `go install ...@vX.Y.Z`, otherwise
  the commit (and whether the tree was modified). It also prints the Go
  toolchain and the stellar-xdr-lens version, since lens renders golden diffs
  and two lens versions can show different output for the same fixture.
  `focus version --json` prints the same with stable keys (`version`,
  `commit`, `modified`, `go`, `lens`), and `focus doctor` starts with the same
  line. (#446)
- `pkg/golden/require`: `Golden.AssertAll` and `Golden.AssertAllParallel`,
  fatal mirrors of the golden table assertions. The parity audit now covers
  `pkg/golden/require` as well as `pkg/focus/require`, which is how the gap was
  found. (#434)
- `AssertContractDataChanged` pins one contract storage key's value before and
  after a transaction: created (`before == nil`), updated or removed
  (`after == nil`), in persistent, temporary (`WithDurability`) or instance
  storage (`InInstanceStorage`), on V0-V4 metas. `WithSpec` compares a struct
  by field name. A failure shows the actual values, the field that differs and
  the contract's other changed storage. (#428)
- `AssertContractUpgraded` and `AssertContractNotUpgraded` read the contract
  instance's executable before and after a transaction, so an upgrade through
  `update_current_contract_wasm` or the absence of one can be asserted.
  Failures print both WASM hashes in hex, with the code size when the meta
  carries the code. (#430)
- `AssertEventsContainInOrder` matches wanted events as an ordered
  subsequence, so unrelated events between them do not fail the test. (#429)
- `require` mirrors for all of the above.

### Changed

- The verify command moved into its own package, `internal/cli`.
- Golden fixtures compare on XDR while keeping a human-readable decoded
  section for review.
- Every exported assertion now takes `t focus.TB` first and `focus.Value` for
  the XDR it checks. `Value` is `any`, so existing calls that pass the SDK type
  keep compiling; what changes is that base64, raw bytes, pointers and decoded
  `*lens.Value`s are accepted too. The `require` mirrors changed the same way.
  (#432)

### Deprecated

- `focus.TestingT`: use `focus.TB`. The alias remains for one release.

### Fixed

- Restored noise suppression and ledger-key command wiring lost in a merge.
- Restored `--mask-addresses` on the flag configuration and allowed anonymized
  and network-passphrase fixtures to verify.

## [0.1.0] - 2025-01-01

### Added

- Initial release: XDR assertions, golden-file scaffolding and the `focus`
  command.
