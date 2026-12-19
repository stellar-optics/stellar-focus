# Changelog

Notable changes to stellar-focus. The library API is not frozen before 1.0
(see [docs/roadmap.md](docs/roadmap.md)), so a minor release may remove
symbols; every removal is listed here.

## Unreleased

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
