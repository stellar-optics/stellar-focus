# Fee-bump testing

A fee-bump envelope wraps an inner transaction in an outer layer that names
a different fee payer and a higher fee bid. It is how a third party pays
for a transaction it did not create — a relayer, a sponsor, a wallet
covering a user's fee — without changing the transaction itself. That
two-layer structure is also what makes fee-bump tests easy to write wrong:
there are two source accounts, two fee figures, two signature sets and,
when the transaction fails, two result codes, and an assertion that reads
the wrong layer passes or fails for the wrong reason.

This guide states which layer each focus assertion reads, and how to assert
on the other one when that is what the test means. A runnable version of
the examples is in
[`examples/fee_bump_test.go`](../../examples/fee_bump_test.go)
(`TestFeeBumpEnvelopeAssertions` and `TestFeeBumpInnerResultCodeExample`);
run it with `go test -run TestFeeBump ./examples/...`.

## Anatomy

```
TransactionEnvelope (fee bump)
|
+-- outer layer  -- signed by the fee payer, pays the fee
|     FeeSource    the account charged the fee
|     Fee          the outer fee bid, in stroops
|     Signatures   the fee payer's signatures over the outer transaction
|
+-- inner transaction (always a V1 transaction) -- the one executed
      SourceAccount  the account the transaction is sourced from
      Fee            the inner transaction's own fee bid
      SeqNum         the inner source account's sequence number
      Memo           the inner transaction's memo
      Operations     the operations the protocol executes
      Signatures     the inner signers' signatures
```

The inner transaction is the transaction the protocol executes: its
operations run, its sequence number is consumed, its memo is recorded. The
outer layer contributes exactly two things — who pays, and how much they
bid. Everything else about the transaction is the inner layer's.

## Which layer an assertion reads

The field assertions read through the wrapper to the inner transaction,
because that is the transaction under test in most suites:

```go
focus.AssertFeeBump(t, envelope, true)        // is it wrapped at all?
focus.AssertSourceAccount(t, envelope, inner) // the INNER source account
focus.AssertMemo(t, envelope, "text: invoice-42")
focus.AssertOperationTypes(t, envelope, "payment")
```

`AssertFeeBump` takes the expected answer as a bool, so the negative case
is asserted the same way: `focus.AssertFeeBump(t, envelope, false)` fails,
naming the fee payer, if the envelope turns out to be wrapped.

### Fee source versus source account

The two accounts are asserted by two different assertions, and confusing
them is the most common fee-bump test bug:

```go
focus.AssertSourceAccount(t, envelope, innerSource)    // who the tx is from
focus.AssertFeeSourceAccount(t, envelope, feePayer)    // who pays the fee
```

`AssertSourceAccount` reads through the fee bump to the inner transaction's
source account. `AssertFeeSourceAccount` checks the outer fee source — the
account actually charged. Both accept assertion options, and both have
fatal mirrors (`require.SourceAccount`, `require.FeeSourceAccount` in
`pkg/focus/require`). If a test expects the relayer to have paid and asserts
it with `AssertSourceAccount`, it is checking the user's account instead,
and will pass or fail independently of who paid. On an envelope that is not
fee-bumped, `AssertFeeSourceAccount` fails saying so — there is no fee
source to check — rather than reporting a mismatch against an empty
address, because the fix is different: either the transaction was never
wrapped, or the assertion wanted `AssertSourceAccount`.

### The fee

The two bids are asserted separately. `AssertFeeBumpFee(t, envelope, want)`
checks the **outer** envelope's bid in stroops: the ceiling the fee source
agreed to pay. `AssertFee(t, envelope, want)` reads through the wrapper,
like the other field assertions, so it checks the **inner** transaction's
own bid — the figure to assert when proving the inner transaction was left
untouched while the outer bid was raised. On an envelope that is not
fee-bumped, `AssertFeeBumpFee` fails saying so, rather than reporting a
mismatch against a bid that does not exist.

## Asserting on the inner transaction explicitly

`InnerEnvelope` returns the inner transaction as base64 XDR, in the form
every assertion accepts, plus a bool reporting whether there was one:

```go
inner, ok := focus.InnerEnvelope(t, envelope)
if ok {
    focus.AssertOperationTypes(t, inner, "payment")
    focus.AssertFee(t, inner, 100) // the inner bid, unambiguously
}
```

An envelope that is not fee-bumped has no inner transaction, and that is
reported as a failure rather than returned as an empty value: a check that
silently compared nothing is a check that always passes.

`AssertFeeBumpInner` is the callback form, for a check that belongs inside
the assertion rather than after it. The check is a function taking the
inner value and returning whether it passed; it is not a want/got
comparison:

```go
focus.AssertFeeBumpInner(t, envelope, func(inner focus.Value) bool {
    return focus.AssertOperationTypes(t, inner, "payment")
})
```

The callback can run any assertion — an equality check against the
unwrapped original is the usual one when proving a relayer did not modify
the transaction it bumped:

```go
focus.AssertFeeBumpInner(t, envelope, func(inner focus.Value) bool {
    return focus.AssertEnvelopeEqual(t, original, inner, focus.IgnoreSignatures())
})
```

The inner check reports its own failure with the usual diff;
`AssertFeeBumpInner` additionally reports when the envelope had no inner
transaction to check, or when no check was given.

## Result codes: isolating the inner failure

A failed fee-bump transaction produces two result codes. The outer code
says the wrapper's outcome — `tx_fee_bump_inner_failed` when the inner
transaction failed, `tx_fee_bump_inner_success` when it succeeded — and the
inner code says why the transaction itself failed, which is usually the
actionable one:

```go
// The outer outcome:
focus.AssertResultCode(t, result, "tx_fee_bump_inner_failed")

// The inner reason, isolated:
focus.AssertFeeBumpInnerResultCode(t, result, "tx_bad_seq")
```

Use `AssertFeeBumpInnerResultCode` when the test means the inner code. It
checks the inner code specifically, and its failure output reports both
layers with plain-English explanations, so a reader can see the outer
wrapper outcome and the inner reason side by side. On success the inner
code is `tx_success`:

```go
focus.AssertFeeBumpInnerResultCode(t, result, "tx_success")
focus.AssertResultCode(t, result, "tx_fee_bump_inner_success")
```

One subtlety: `AssertResultCode` on a fee-bump result accepts the inner
code as well as the outer one, since the inner code is usually the one a
test means. That leniency is convenient but it means
`AssertResultCode(t, result, "tx_bad_seq")` does not prove which layer
produced the code. When the layer is the point — regression tests for
relayer error handling, say — pin the inner code with
`AssertFeeBumpInnerResultCode` and the outer code with the
`tx_fee_bump_*` forms. `AssertSucceeded` and `AssertFailed` remain the
right assertions when only the overall outcome matters. The fatal mirror
is `require.FeeBumpInnerResultCode`.

If the result is not a fee-bump result at all,
`AssertFeeBumpInnerResultCode` says so, naming the outer code it found,
rather than reporting a misleading code mismatch.

## Signature layers

There are two signature sets: the fee payer's signatures over the outer
transaction, and the inner signers' signatures over the inner transaction.
The signer assertions pool both sets:

```go
focus.AssertSignaturesPresent(t, envelope, feePayerKey, innerSignerKey)
focus.AssertSignedBy(t, envelope, feePayerKey)
focus.AssertSignatureHints(t, envelope, hint)
focus.AssertSignatureThreshold(t, envelope, 2, keyA, keyB, keyC)
focus.AssertSignatureCount(t, envelope, 2)
```

Pooling is deliberate: a test usually wants to know that a given key
signed, without first working out which set the envelope puts the signature
in. The failure message labels each signature with the set it came from
(`inner` or `fee-bump`), so a missing or unexpected signer can be placed.
Matching is by the four-byte signature hint the protocol derives from the
signer's key — the envelope carries hints, not public keys — which is the
same attribution rule the protocol itself applies. There is no
`AssertSignerPresent`; the all-of form is `AssertSignaturesPresent`, the
strkey-only form is `AssertSignedBy`, and the M-of-N form is
`AssertSignatureThreshold`. The
[multisig and signatures cookbook](../cookbook/multisig_and_signatures.md)
covers signer forms (including pre-auth-tx, hash-x and signed-payload
signers) in depth.

When a test must prove a signature is on a specific layer — that the inner
transaction was signed by its own signers before it was bumped, say —
assert on the inner value, which carries only the inner set:

```go
inner, ok := focus.InnerEnvelope(t, envelope)
if ok {
    focus.AssertSignedBy(t, inner, innerSignerKey)
    focus.AssertSignatureCount(t, inner, 1)
}
```

Conversely, a fee payer key that is not also an inner signer can only have
signed the outer layer, so `AssertSignedBy(t, envelope, feePayerKey)`
against the wrapped envelope is an outer-layer check in practice — but it
is the distinctness of the key, not the assertion, that makes it one. If
the same account is both inner source and fee payer, only the pooled
statement is available from the wrapped envelope, and the inner-value form
above is how the layers are separated.

## Common failures and what they mean

| Failure | Likely cause | What to check |
| --- | --- | --- |
| `AssertFeeBump: transaction is not fee-bumped, want it to be` | The builder returned the inner transaction unwrapped, or the bump step was skipped on an error path | The code path that wraps; assert `AssertFeeBump(t, envelope, true)` before the layer-specific checks so this is the failure you see |
| `AssertSourceAccount` fails with the fee payer's address, or passes when it should not | The test asserted the payer with the source assertion, or vice versa | `AssertSourceAccount` is the inner source; `AssertFeeSourceAccount` is the payer |
| `AssertFee` is off by exactly the bump amount | The test pinned the inner bid, but `AssertFee` on a wrapped envelope reads the outer bid (or vice versa) | `AssertFee` on the envelope for the outer bid; `AssertFee` on the `InnerEnvelope` value for the inner bid |
| `AssertResultCode` reports `tx_fee_bump_inner_failed` where `tx_bad_seq` was wanted | The outer wrapper code was compared against an inner expectation | `AssertFeeBumpInnerResultCode(t, result, "tx_bad_seq")` for the inner reason |
| `AssertFeeBumpInnerResultCode` says the result is not a fee-bump result | The result came from submitting the inner transaction directly, or from a fixture of the unwrapped transaction | Which envelope was submitted; the outer code named in the message |
| A signer assertion fails although the key "signed" | The signature is on the other layer from the one the test assumed, or the inner transaction was re-signed after bumping and the set changed | The `inner`/`fee-bump` labels in the failure output; assert on the `InnerEnvelope` value to isolate the inner set |
| `InnerEnvelope` reports no inner transaction | The value is a plain V1 envelope | `AssertFeeBump(t, envelope, true)` first; check the fixture or builder actually wraps |
| Envelope equality fails only in signatures after a bump | The comparison is against the pre-bump original, whose signature set differs | Compare against the inner value with `AssertFeeBumpInner`, adding `focus.IgnoreSignatures()` if signing order or set legitimately varies |

## Related guides

- [Migrating from testify and go-cmp](../migration/from_testify.md) — the
  general assertion mapping this guide builds on.
- [Multisig and signatures cookbook](../cookbook/multisig_and_signatures.md)
  — signer assertions, thresholds and hints.
- [Protocol versioning](protocol_versioning.md) — keeping fee-bump fixtures
  organised across protocol upgrades.
