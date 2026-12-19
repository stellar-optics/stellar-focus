# Benchmarking and assertion performance tuning

Large suites compare thousands of envelopes, transaction results, metas and
ledger changes. A single assertion is fast, but the cost adds up when a test
tree decodes the same payload repeatedly, runs giant tables sequentially, or
turns on exhaustive failure diffs for every case. This guide explains how to
measure assertion cost and how to reduce it without weakening what a test
checks.

## Benchmark methodology

Run the focused benchmarks with:

```sh
go test -bench=. -benchmem ./pkg/focus/...
go test -bench=. -benchmem ./pkg/golden
```

The issue-tracking shorthand for both packages is:

```sh
go test -bench=. -benchmem ./pkg/focus/...
```

Run the suite with the same machine, Go version, `GOMAXPROCS` and `-count=1`
when comparing results. Do not compare numbers across machines or CPU counts:
the `-N` suffix Go prints (`-2`, `-4`, …) is `GOMAXPROCS`, and it changes the
result. Use `-timeout` when benchmarking very large fixtures.

Useful variants while investigating a regression:

```sh
# Compare against the recorded baseline on the same machine.
go test ./pkg/focus ./pkg/golden -run '^$' -bench . -benchmem -count=1

# Measure a single benchmark.
go test ./pkg/focus -run '^$' -bench 'BenchmarkAssertEnvelopeEqual_Match$' -benchmem

# Profile CPU or allocations.
go test ./pkg/focus -run '^$' -bench 'BenchmarkAssertEnvelopeEqual_Mismatch$' \
  -benchmem -cpuprofile cpu.out -memprofile mem.out
go tool pprof -top cpu.out
```

The authoritative list of benchmark names lives beside the code in
`pkg/focus/bench_test.go`, `pkg/focus/benchmark_test.go` and
`pkg/golden/bench_test.go`. Recent baseline output and allocation stats are
recorded in [docs/benchmarks.md](../benchmarks.md).

### What the numbers mean

- **Equality checks** (`BenchmarkAssertEnvelopeEqual_*`,
  `BenchmarkAssertResultEqual_*`, `BenchmarkAssertMetaEqual_*`) measure
  resolving and decoding both inputs plus computing the structural diff.
- **Golden serialization** (`BenchmarkGolden_Assert`, `_Load`, `_Save`,
  `BenchmarkIndentedVsCompactJSON`) measures fixture I/O and JSON work.
- **Ledger assertions** (`BenchmarkAssertLedgerEntries_HighVolume`,
  `BenchmarkAssertOperations_HighVolume`) measure hot loops including ledger
  key comparison and operation dispatch.
- **Ignore-rule filtering** (`BenchmarkIgnorePaths_Filter`) measures wildcard
  matching against every changed path.

In the current baseline a passing envelope assertion costs about 30 µs and
231 allocations, almost all of it decoding the two envelopes. A failing
assertion costs about 15 µs more for the diff and message rendering. Decoding
(`BenchmarkLensDecode`, ~80 µs) and untyped auto-detection
(`BenchmarkAssertEqual_AutoDetect`, ~171 µs) dominate; the structural diff
itself (`BenchmarkLensDiff`, ~3 µs) is small. That tells you where tuning pays
off: avoid repeated decoding and avoid untyped entry points before worrying
about diff rendering.

## Performance flags and options

### Typed assertions and explicit types

Use the typed assertion (`AssertEnvelopeEqual`, `AssertResultEqual`,
`AssertMetaEqual`) and the typed coercion path (`AssertEqualAs` with a
`typeName`) rather than `AssertEqual`'s auto-detection. Detection is
ambiguous for short payloads and costs roughly an order of magnitude more
allocation and time:

```go
// Slow: type detection on every call.
focus.AssertEqual(t, want, got)

// Faster: the type is known.
focus.AssertEnvelopeEqual(t, want, got)
```

### `WithFastDiff`

`WithFastDiff(true)` is **not exported by this release**. `pkg/focus` does not
currently offer an option that swaps exhaustive AST diffing for a
short-circuiting byte check; every equality assertion decodes both inputs with
lens and computes the structural diff, and there is no field-diff bypass flag
to enable. Do not write code against a `WithFastDiff` option — it will not
compile.

If the structural diff is too expensive for a hot path, use these supported
alternatives instead:

1. **Pre-decode once into `*lens.Value` and reuse it.** `coerce` returns an
   existing `*lens.Value` without decoding it again. Build the decoded value
   once and pass it to every assertion in the loop.
2. **Compare bytes before calling the assertion** when only equality matters
   and a failure message is not needed. `focus.Encode` returns the canonical
   base64 XDR string and the decoded value; compare the strings with `==`.
   Only call `AssertEnvelopeEqual` when they differ, so the expensive diff is
   paid on failure rather than on every passing case.
3. **Narrow the diff with options.** `WithMaxChanges(n)` and
   `WithDiffContext(lines)` cap failure rendering; `WithDiffContext(0)` shows
   only changed fields. These reduce failure output and allocations, not the
   passing-path decode.
4. **Sort only what is unordered.** `SortFootprint()` and `SortPath(...)`
   clone and re-sort trees before diffing. Do not enable a sort rule unless
   the array really is a set; a stale rule also fails the assertion.

### Options that affect golden fixture cost

- **`golden.WithCompact(true)`** stores fixtures as single-line canonical
  JSON. It reduces repository and file size, but the current serializer is
  slower to marshal compact output than indented JSON (about 24 µs vs 7 µs per
  small fixture) while unmarshalling is slightly faster (about 53 µs vs
  61 µs). Use it for size, not for speed, and keep fixtures reviewable where
  diffs matter.
- **`golden.WithNoiseSuppression(true)`** (the default) normalizes volatile
  fields before comparison. Disable it only for tests that intentionally
  assert those fields; disabling it can avoid normalization work but makes
  rebuilt transactions drift.
- **`golden.WithDiffContext(lines)`** trims unchanged siblings around a
  mismatch. On large fixtures this keeps failure output small.
- **Streaming diff.** Fixtures larger than 1 MiB automatically switch to the
  streaming diff in `pkg/golden/stream_diff.go`, which holds less memory than
  the in-memory path.

## Memory reuse strategies

### Decode once, assert many times

Every assertion accepts an already-decoded `*lens.Value`. Decoding is the
single most expensive step (~80 µs and ~96 KiB per envelope in the baseline).
If a test asks several questions about the same envelope, result or meta,
decode it once:

```go
_, decoded, err := focus.Encode(envelope, "TransactionEnvelope")
if err != nil {
    t.Fatal(err)
}

// Each of these reuses the decoded tree instead of base64-decoding and
// XDR-decoding the payload again.
focus.AssertSourceAccount(t, decoded, source)
focus.AssertSequence(t, decoded, 4242)
focus.AssertPayment(t, decoded, 0, dest, 50_0000000, "native")
```

`focus.Encode` also returns the canonical base64 string, so the same call
serves both byte comparison and decoded assertions.

### Avoid redundant base64 encoding and decoding

- Do not store a payload as base64, decode it, re-encode it and pass the
  string back into another assertion in a loop.
- `coerce` re-encodes raw `[]byte` and `xdr.*` values to base64 internally
  before decoding them, so passing the same struct to many assertions repeats
  that work. Pass the decoded `*lens.Value` instead.
- Decode fixture payloads once at the top of a table test, not inside each
  sub-case.
- When building fixtures in memory, keep the `xdr.*` value and use
  `golden.Build` once rather than marshalling and unmarshalling per assertion.

### Reuse tables and avoid allocations in hot loops

- Build the table of `golden.Case` values once; `AssertAll` and
  `AssertAllParallel` do not copy values unnecessarily.
- Avoid allocating a fresh `Golden` per assertion when the options are the
  same; construct one per test or share it safely (comparison state is
  protected, and custom normalizers must be pure functions — see
  `golden.WithCustomNormalizer`).
- Keep ignore patterns specific and small. `IgnorePaths` is the most
  expensive passing case in the baseline (~53 µs with eight wildcard
  patterns).

### Allocation profile expectations

The baseline envelope equality assertion allocates about 13.5 KiB / 231
objects when equal and about 20.6 KiB / 325 objects when different. Golden
load allocates about 155 KiB / 1595 objects and golden save about 113 KiB /
16 objects. If a change moves those counts materially, investigate before
merging — a regression in allocations usually shows up first as slower CI, not
as a failing test.

## CI optimization tips

### Saturate multi-core runners with `AssertAllParallel`

`golden.AssertAll` runs table cases one after another. When the test value
supports subtests (`*testing.T`), `golden.AssertAllParallel` launches every
case as a parallel subtest and collects results thread-safely in table order:

```go
g := golden.New(t, golden.WithDir("testdata/envelopes"))
if !g.AssertAllParallel([]golden.Case{
    {Name: "payment_v1", Value: gotPaymentV1},
    {Name: "payment_v2", Value: gotPaymentV2},
    {Name: "fee_bump", Value: gotFeeBump},
}) {
    t.FailNow()
}
```

On a multi-core runner this keeps CPUs busy across the decode-heavy cases.
Keep these rules in mind:

- **Each case must be independent.** Do not share mutable state or write to
  the same fixture path from two cases.
- **Use sequential `AssertAll` when updating fixtures.** Run
  `go test ./... -focus.update` without parallel subtests so recording is
  deterministic and easy to review.
- **CI should never run `-focus.update`.** Fixture changes arrive as reviewed
  diffs.
- **Do not combine parallel table cases with `t.Setenv`** or other test APIs
  that forbid parallel descendants.
- **Split large suites across packages/jobs** as well as cases. Go's test
  runner parallelizes packages, and `go test ./... -p <N>` controls that
  package-level concurrency.

### Other CI settings

- Use `-count=1` when collecting benchmark baselines so the Go test cache does
  not hide a rerun.
- Run benchmarks in a separate job from the race-enabled test suite.
  `-race` adds overhead that distorts ns/op numbers; keep race coverage but
  benchmark without it.
- Cache the Go build cache and modules in CI; benchmark jobs should not be
  dominated by compilation.
- Use `-short` to skip especially large golden suites on pull requests only if
  a scheduled job still runs them in full.
- Keep fixture files compressed or compact only if repository size is the
  bottleneck; measure load/marshal time first, because compact marshalling is
  currently slower.

## A practical tuning checklist

1. Run the baseline benchmarks on the CI runner class you use.
2. Switch repeated assertions on the same value to a pre-decoded
   `*lens.Value`.
3. Replace `AssertEqual` auto-detection with the typed assertion or
   `AssertEqualAs`.
4. Convert large golden tables from `AssertAll` to `AssertAllParallel`.
5. Audit ignore and sort rules; remove stale or overly broad patterns.
6. Trim failure output with `WithDiffContext` and `WithMaxChanges` on large
   fixtures.
7. Re-run the benchmarks with `-count=1` and compare allocations as well as
   ns/op.

## Related documentation

- [Benchmarks](../benchmarks.md) — recorded baseline output and allocation
  stats.
- [Golden fixtures guide](../golden_fixtures_guide.md) — fixture formats and
  CI integration.
- [Architecture](../architecture.md) — why decoding and diffing live in lens.
- [Fuzz and property testing](fuzz_and_property_testing.md) — using the same
  hot paths with randomized inputs.
