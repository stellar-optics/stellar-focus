# Migrating from testify and go-cmp to focus

This guide is for a Go test suite that already asserts on Stellar XDR with
[testify](https://github.com/stretchr/testify) (`assert`/`require`), with
[go-cmp](https://github.com/google/go-cmp), or with both. focus does not
replace either library. It replaces the assertions where the value under
test is XDR — an envelope, an operation, a result, a meta — because those
are the assertions where a generic equality check can only report that two
base64 strings, or two generated structs, differ somewhere.

Nothing here requires a flag day. focus assertions take the same `*testing.T`
testify takes, the error adapters below let a testify suite adopt focus one
assertion at a time, and `pkg/focus` imports neither testify nor gomock, so
adopting focus adds no assertion framework to your dependency graph.

## The mapping at a glance

| What you write today | What to write instead |
| --- | --- |
| `assert.Equal(t, wantXDR, gotXDR)` on envelope base64 | `focus.AssertEnvelopeEqual(t, want, got, opts...)` |
| `require.Equal(t, wantXDR, gotXDR)` | `require.EnvelopeEqual(t, want, got, opts...)` from `pkg/focus/require` |
| `assert.Equal(t, wantOp, gotOp)` on two `xdr.Operation` values | `focus.AssertOperationsEqual(t, want, got, opts...)` |
| `assert.Equal(t, xdr.TransactionResultCodeTxBadSeq, result.Result.Code)` | `focus.AssertResultCode(t, result, "tx_bad_seq")` |
| `assert.True(t, result.Success())` / checking a success code by hand | `focus.AssertSucceeded(t, result)` |
| `assert.False(t, result.Success())` | `focus.AssertFailed(t, result)` |
| `assert.Equal(t, "txSUCCESS", horizonResultCode)` | `focus.AssertResultCode(t, result, "tx_success")` |
| `cmp.Diff(want, got, cmpopts.IgnoreFields(...))` on XDR structs | `focus.AssertEnvelopeEqual(t, want, got, focus.IgnorePaths(...))` |
| A snapshot string of expected base64 in the test source | A golden fixture via `pkg/golden` (see below) |
| `mock.EXPECT().Submit(gomock.Any())` where the argument is XDR | `mock.EXPECT().Submit(focus.MatchSequence(42))` or `focus.Match(...)` |
| `assert.NoError(t, err)`, `assert.Equal(t, 3, len(items))`, HTTP status checks | Keep testify. See [What to keep in testify](#what-to-keep-in-testify). |

Two naming traps are worth stating plainly, because both are guesses a
migrating developer will make:

- There is no `AssertTransactionResult`. The result assertions are
  `AssertSucceeded`, `AssertFailed` and `AssertResultCode`.
- Result codes are the short forms Horizon returns — `"tx_success"`,
  `"tx_bad_seq"`, `"payment_underfunded"` — not the generated XDR constant
  names and not Horizon's upper-case spellings such as `"txSUCCESS"`. Passing
  a constant name is reported as such, with the short form to use instead,
  rather than as a bare mismatch.

Every focus assertion accepts the value in whatever form your code already
holds it: a base64 string, raw `[]byte`, any `xdr.*` value, or an
already-decoded `*lens.Value`. A migration therefore rarely needs a
conversion step at the call site; the `want` you built as a struct and the
`got` your builder returned as base64 can be compared directly.

## Envelopes and operations

The most common testify assertion on Stellar code compares two base64
strings. The direct replacement names the type and accepts ignore options
for the fields that legitimately vary between runs:

```go
// Before
assert.Equal(t, wantXDR, gotXDR)

// After
focus.AssertEnvelopeEqual(t, want, got, focus.IgnoreVolatile())
```

`IgnoreVolatile()` ignores the sequence number, signatures and time bounds:
the three things a rebuilt transaction differs in on every run. If your old
test compared structs and zeroed those fields before comparing, the ignore
options below are the replacement for that bookkeeping.

For a single operation — the unit a builder function often returns —
`AssertOperationsEqual` compares two `Operation` values the same way:

```go
focus.AssertOperationsEqual(t, wantOp, gotOp)
```

When the assertion is really about the shape of the transaction rather than
byte-for-byte equality, the field assertions usually say it better than an
equality check against a fully built expected envelope:

```go
focus.AssertOperationTypes(t, got, "payment", "change_trust")
focus.AssertFee(t, got, 100)
focus.AssertMemo(t, got, "text: invoice-42")
focus.AssertSourceAccount(t, got, sourceKey)
```

## What a failure looks like

The reason to migrate is the failure output. A testify equality failure on
base64 is, in generic shape (illustrative, not a captured transcript):

```
    Error:  Not equal:
            expected: "AAAAAgAAAACS05bpJAmO8a9VODCyfbOCmh2YkUIwQLxzJkMlvAwp/AAAAGQ..."
            actual  : "AAAAAgAAAACS05bpJAmO8a9VODCyfbOCmh2YkUIwQLxzJkMlvAwp/AAAAGQ..."
```

The two strings differ somewhere; finding where is left to the reader. The
same change through focus names the field path and renders the amount in
XLM as well as stroops:

```
    payment_test.go:29: AssertEnvelopeEqual: envelopes differ — 1 difference
        (ignored: **.SeqNum)

          TransactionEnvelope

          ~ V1.Tx.Operations[0].Body.PaymentOp.Amount
              - 1000000000 100.0000000 (stroops: 1000000000)
              + 2000000000 200.0000000 (stroops: 2000000000)

        want  AAAAAgAAAACS05bpJAmO8a9V…  (172 bytes base64)
        got   AAAAAgAAAACS05bpJAmO8a9V…  (172 bytes base64)
```

Three properties of that output matter during a migration. The ignored
paths are named, so a reader can see what the comparison chose not to check.
The base64 is still present, truncated, for anyone who wants to paste it
into a decoder. And because focus assertions report through `t.Errorf`
rather than stopping the test, several of them in one test all report in a
single run — the same behaviour as testify's `assert`, as opposed to
`require`.

## Result codes

Result assertions take the whole result value and a short code, instead of
reaching into the generated union to extract a code first:

```go
focus.AssertSucceeded(t, result)
focus.AssertFailed(t, result)
focus.AssertResultCode(t, result, "tx_bad_seq")
focus.AssertOperationFailed(t, result, 0, "payment_underfunded")
```

A failure carries lens's plain-English explanation of both the code that
occurred and the code that was wanted, so the message explains the failure
rather than restating it. Fee-bump results have two codes — an outer code
and the inner transaction's — and are covered in the
[fee-bump testing guide](../guides/fee_bump_testing.md).

## Ignore options, and the go-cmp equivalents

go-cmp users usually arrive with `cmpopts.IgnoreFields`,
`cmpopts.IgnoreTypes` or a hand-written `cmp.FilterPath` that drops the
volatile fields of a generated XDR struct. The focus equivalents work over
the decoded XDR tree rather than over Go struct fields, and the mapping is
close but not exact:

| go-cmp | focus |
| --- | --- |
| `cmpopts.IgnoreFields(xdr.Transaction{}, "SeqNum")` | `focus.IgnoreSequence()`, or `focus.IgnorePaths("**.SeqNum")` |
| Ignoring `Signatures` fields wherever they appear | `focus.IgnoreSignatures()` |
| Ignoring time-bound fields | `focus.IgnoreTimeBounds()` |
| Ignoring the fee | `focus.IgnoreFee()` |
| Ignoring source accounts (generated funding account per run) | `focus.IgnoreSourceAccount()` |
| The usual combination of the above | `focus.IgnoreVolatile()` — sequence, signatures and time bounds |
| `cmp.FilterPath(...)` dropping one specific field | `focus.IgnorePaths("V1.Tx.Operations[0].Body.PaymentOp.Amount")` |
| `cmpopts.IgnoreTypes(...)` | No direct equivalent; see below |

`IgnorePaths` patterns match the dotted paths lens reports, such as
`V1.Tx.Operations[0].Body.PaymentOp.Amount`. A `*` segment matches one path
segment, `**` matches any depth, indexes accept `[*]`, matching is
case-insensitive, and a pattern is anchored to the tail of a path too, so
`operations[*].sourceaccount` needs no `V1.Tx.` prefix. Patterns are
validated when the option is constructed, so a malformed pattern fails
immediately instead of silently matching nothing.

Two deliberate behaviours differ from go-cmp and are worth knowing before
you rely on them:

- **Ignored paths are always named in the failure output.** A silently
  discarded difference is how an assertion library stops being trustworthy.
- **An ignore pattern that matches nothing is reported as a failure**, even
  when the values are otherwise equal. A stale pattern is a test quietly
  weakening, and the moment it stops matching — after a protocol upgrade
  renames or removes a field, say — is the only moment anyone would notice.
  When this fires, delete or fix the pattern; do not widen it until it
  matches something again.

On `IgnoreTypes`: there is deliberately no type-level ignore. XDR unions
mean the type of a node is often the thing under test — a `PaymentOp` that
became a `PathPaymentStrictReceiveOp` is a real difference, not noise — so
ignoring by type would hide exactly the changes these assertions exist to
catch. The closest equivalent is an `IgnorePaths` pattern naming the field
wherever it appears (`"**.SeqNum"`), which keeps the decision visible in the
failure output. Where a value varies but its shape still matters, prefer
normalizing over ignoring: `focus.NormalizePath` rewrites values at
matching paths before comparison, and `focus.NormalizeAddress` maps
per-run generated addresses to stable aliases so a test still proves who
paid whom.

## Adopting incrementally: the adapters

A suite does not have to change its assertion style to get focus diffs.
`focus.Check` runs any focus assertion and returns its failure as an error,
which testify already knows how to report:

```go
assert.NoError(t, focus.Check(func(t focus.TB) bool {
    return focus.AssertEnvelopeEqual(t, want, got, focus.IgnoreVolatile())
}))

require.NoError(t, focus.Check(func(t focus.TB) bool {
    return focus.AssertSequence(t, envelope, 42)
}))
```

The error carries the exact text the direct assertion would have reported —
the field path, the enriched values, the whole diff — so nothing is lost by
going through testify. The result assertions have shorthand adapters for
the cases mock-heavy suites check most often:

```go
assert.NoError(t, focus.ErrResultCode(result, "tx_bad_seq"))
assert.NoError(t, focus.ErrSucceeded(result))
assert.NoError(t, focus.ErrFailedOperations(result, 1))
```

`ErrSucceeded`, `ErrFailed`, `ErrResultCode`, `ErrOperationSucceeded`,
`ErrOperationFailed` and `ErrFailedOperations` cover the result family;
`Check` covers everything else. Neither adapter imports testify: the error
is an ordinary `error`, and any framework that accepts one — testify,
gocheck, a plain `if err != nil` — can report it.

For gomock, `focus.Matcher` declares the `Matches`/`String` method set
gomock requires, again without importing it, and the `Match*` constructors
build matchers from the common assertions:

```go
mock.EXPECT().Submit(focus.MatchSequence(42), focus.MatchSucceeded())
mock.EXPECT().Submit(gomock.Any(), focus.Match(
    "a transaction with sequence 42",
    func(t focus.TB, v focus.Value) bool {
        return focus.AssertSequence(t, v, 42)
    }))
```

This replaces the `gomock.Any()` that XDR arguments usually get, which is
where a mock expectation silently stops checking the transaction at all.

## `require` mirrors

Where a failed comparison makes the rest of the test meaningless, use the
fatal mirrors in `pkg/focus/require`. The naming follows testify's split —
the `Assert` prefix is dropped — and the failure message is identical:

```go
import focusrequire "github.com/stellar-optics/stellar-focus/pkg/focus/require"

focusrequire.EnvelopeEqual(t, want, got, focus.IgnoreVolatile())
focusrequire.ResultCode(t, result, "tx_bad_seq")
```

The import is aliased here because a migrating suite usually already has
testify's `require` in scope; alias whichever of the two the file uses less.
Mirrors exist for the assertion family generally — `OperationsEqual`,
`Succeeded`, `SourceAccount`, `Fee`, `SignaturesPresent`, `FeeBump` and so
on — and the golden files have their own mirror in `pkg/golden/require`.

## Golden files instead of snapshot strings

Many suites keep the expected envelope as a base64 constant in the test
source, updated by hand (or by copying the actual value out of a failure
message) whenever the builder changes. That constant is unreviewable: a
pull request shows one opaque string replaced by another.

A golden fixture stores the same XDR as the source of truth, with the
decoded tree beside it, so the pull-request diff shows which field changed:

```go
func TestPaymentEnvelope(t *testing.T) {
    g := golden.New(t,
        golden.WithDir("testdata/v21"),
        golden.WithType("TransactionEnvelope"),
        golden.WithOptions(focus.IgnorePaths("**.SeqNum")),
    )
    g.Assert("payment", BuildPayment(dest, "100"))
}
```

The fixture is `testdata/v21/payment.golden.json`, in the `focus/v1` format.
When it does not exist yet, or the value has deliberately changed, re-record
it with:

```sh
go test ./... -focus.update
```

and review the fixture diff before committing it, exactly as you would
review a code change. `golden.WithIgnorePaths("**.SeqNum")` is the tracked
variant of passing ignore rules through `WithOptions`: the rule's call site
is recorded so that `-focus.prune-ignores` can warn when it stops matching
anything. Fixtures captured from a live network also carry provenance —
network, ledger, transaction hash and capture time — which is what
`focus verify` later re-checks against the chain. The
[golden fixtures guide](../golden_fixtures_guide.md) covers the format and
CI integration, and the
[protocol versioning guide](../guides/protocol_versioning.md) covers
organising fixtures across protocol upgrades.

## What to keep in testify

focus asserts on XDR. It is not a general assertion library, and migrating
non-XDR assertions into it would make a suite worse, not better. Keep in
testify (or plain `testing`, where that is what the suite uses):

- Error checks: `assert.NoError`, `assert.ErrorIs`, `assert.ErrorContains`
  on ordinary Go errors. The adapters above exist so focus failures can
  travel through these, not to replace them.
- Plain Go values: counts, lengths, strings, maps, HTTP status codes,
  durations, and the non-XDR fields of your own structs.
- `assert.Eventually`, `assert.Panics`, mock call counts, and anything else
  about the behaviour of the code rather than the shape of the XDR.
- Table-test bookkeeping and subtest naming.

A migrated test usually ends up using both: testify for the plumbing, focus
for the transaction. That is the intended end state, not a halfway house.

## Migration checklist

1. Add the dependency: `go get github.com/stellar-optics/stellar-focus`.
   Requires Go 1.25 or later.
2. Find the XDR assertions: search for `assert.Equal`/`require.Equal` calls
   whose arguments are base64 strings, `xdr.*` values, or result codes, and
   for `cmp.Diff` calls over XDR structs.
3. Replace envelope and operation equality first — that is where the
   failure output improves most — adding `focus.IgnoreVolatile()` wherever
   the old test zeroed sequence, signatures or time bounds before
   comparing. Convert remaining field-zeroing into `IgnorePaths` patterns.
4. Replace result-code extraction with `AssertResultCode` using short
   codes, and success checks with `AssertSucceeded`/`AssertFailed`. Where
   the suite's style is `assert.NoError`, use the `Err*` adapters or
   `focus.Check` instead of changing the style.
5. Replace `gomock.Any()` on XDR arguments with `Match*` matchers where
   the argument's content matters.
6. Move base64 snapshot constants into golden fixtures, one directory per
   protocol version if the suite spans an upgrade, and delete the constants.
7. Run the suite. If a stale-ignore failure appears, the pattern no longer
   matches anything: fix or delete it rather than widening it.
8. Leave the remaining testify assertions where they are.

## Related guides

- [Fee-bump testing](../guides/fee_bump_testing.md) — inner versus outer
  assertions, fee source versus source account, and result-code isolation.
- [Protocol versioning](../guides/protocol_versioning.md) — fixture layout
  across protocol upgrades, and reviewing `-focus.update` changes.
- [Golden fixtures guide](../golden_fixtures_guide.md) — fixture anatomy
  and CI integration.
- [Multisig and signatures cookbook](../cookbook/multisig_and_signatures.md)
  — signer assertions in depth.
