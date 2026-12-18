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

### Changed

- The verify command moved into its own package, `internal/cli`.
- Golden fixtures compare on XDR while keeping a human-readable decoded
  section for review.

### Fixed

- Restored noise suppression and ledger-key command wiring lost in a merge.
- Restored `--mask-addresses` on the flag configuration and allowed anonymized
  and network-passphrase fixtures to verify.

## [0.1.0] - 2025-01-01

### Added

- Initial release: XDR assertions, golden-file scaffolding and the `focus`
  command.
