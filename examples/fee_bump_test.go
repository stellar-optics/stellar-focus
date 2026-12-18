package examples_test

import (
	"bytes"
	"testing"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

// This file is the runnable companion to docs/guides/fee_bump_testing.md.
// It builds a fee-bump envelope and its result entirely offline — no
// network, no funded accounts — and asserts on each layer separately:
// the outer fee payer and fee bid, the inner transaction that executes,
// the two signature sets, and the inner result code inside the outer one.

// feeBumpExampleEnvelope wraps a one-payment inner transaction (sourced
// from testSource, fee bid 100 stroops) in a fee-bump envelope whose fee
// source is testDest with a 200-stroop bid. Each layer carries one
// signature, from its own account.
func feeBumpExampleEnvelope(t *testing.T) xdr.TransactionEnvelope {
	t.Helper()

	inner := xdr.TransactionV1Envelope{
		Tx: xdr.Transaction{
			SourceAccount: feeBumpExampleMuxed(t, testSource),
			Fee:           100,
			SeqNum:        4242,
			Cond:          xdr.Preconditions{Type: xdr.PreconditionTypePrecondNone},
			Memo:          xdr.Memo{Type: xdr.MemoTypeMemoNone},
			Operations: []xdr.Operation{{
				Body: xdr.OperationBody{
					Type: xdr.OperationTypePayment,
					PaymentOp: &xdr.PaymentOp{
						Destination: feeBumpExampleMuxed(t, testDest),
						Asset:       xdr.Asset{Type: xdr.AssetTypeAssetTypeNative},
						Amount:      50_0000000, // 50 XLM, in stroops
					},
				},
			}},
		},
		Signatures: []xdr.DecoratedSignature{feeBumpExampleSignature(t, testSource)},
	}

	return xdr.TransactionEnvelope{
		Type: xdr.EnvelopeTypeEnvelopeTypeTxFeeBump,
		FeeBump: &xdr.FeeBumpTransactionEnvelope{
			Tx: xdr.FeeBumpTransaction{
				FeeSource: feeBumpExampleMuxed(t, testDest),
				Fee:       200,
				InnerTx: xdr.FeeBumpTransactionInnerTx{
					Type: xdr.EnvelopeTypeEnvelopeTypeTx,
					V1:   &inner,
				},
			},
			Signatures: []xdr.DecoratedSignature{feeBumpExampleSignature(t, testDest)},
		},
	}
}

// feeBumpExampleMuxed renders an account as the muxed form envelopes carry.
func feeBumpExampleMuxed(t *testing.T, addr string) xdr.MuxedAccount {
	t.Helper()
	aid := mustAccountID(t, addr)
	return aid.ToMuxedAccount()
}

// feeBumpExampleSignature builds a decorated signature carrying the hint
// the protocol derives for addr. The signature bytes are filler: focus
// checks which signers are present by hint, it does not verify signatures.
func feeBumpExampleSignature(t *testing.T, addr string) xdr.DecoratedSignature {
	t.Helper()

	version, err := strkey.Version(addr)
	if err != nil {
		t.Fatalf("reading the version of %s: %v", addr, err)
	}
	raw, err := strkey.Decode(version, addr)
	if err != nil {
		t.Fatalf("decoding %s: %v", addr, err)
	}
	var hint xdr.SignatureHint
	copy(hint[:], raw[len(raw)-4:])
	return xdr.DecoratedSignature{
		Hint:      hint,
		Signature: xdr.Signature(bytes.Repeat([]byte{0x5a}, 64)),
	}
}

// feeBumpExampleResult builds a fee-bump transaction result whose outer
// code wraps the given inner code, the way the protocol records it.
func feeBumpExampleResult(outer, inner xdr.TransactionResultCode) xdr.TransactionResult {
	var ops *[]xdr.OperationResult
	if inner == xdr.TransactionResultCodeTxSuccess || inner == xdr.TransactionResultCodeTxFailed {
		empty := []xdr.OperationResult{}
		ops = &empty
	}
	return xdr.TransactionResult{
		FeeCharged: 200,
		Result: xdr.TransactionResultResult{
			Code: outer,
			InnerResultPair: &xdr.InnerTransactionResultPair{
				TransactionHash: xdr.Hash{1, 2, 3},
				Result: xdr.InnerTransactionResult{
					FeeCharged: 0,
					Result: xdr.InnerTransactionResultResult{
						Code:    inner,
						Results: ops,
					},
				},
			},
		},
	}
}

func TestFeeBumpEnvelopeAssertions(t *testing.T) {
	t.Parallel()

	envelope := feeBumpExampleEnvelope(t)

	// The wrapper: is it fee-bumped, who pays, and what did they bid?
	focus.AssertFeeBump(t, envelope, true)
	focus.AssertFeeSourceAccount(t, envelope, testDest)
	focus.AssertFeeBumpFee(t, envelope, 200) // the outer bid

	// Field assertions read through the wrapper to the inner transaction —
	// the one the protocol executes.
	focus.AssertSourceAccount(t, envelope, testSource)
	focus.AssertSequence(t, envelope, 4242)
	focus.AssertOperationTypes(t, envelope, "payment")
	focus.AssertPayment(t, envelope, 0, testDest, 50_0000000, "native")

	// AssertFee reads through to the inner bid; AssertFeeBumpInner runs a
	// check against the inner transaction alone.
	focus.AssertFee(t, envelope, 100)
	focus.AssertFeeBumpInner(t, envelope, func(inner focus.Value) bool {
		return focus.AssertFee(t, inner, 100) &&
			focus.AssertSourceAccount(t, inner, testSource)
	})

	// InnerEnvelope hands the inner transaction back as a value of its own,
	// for assertions that should not see the wrapper at all — here, that
	// the inner signature set contains only the inner source.
	inner, ok := focus.InnerEnvelope(t, envelope)
	if !ok {
		t.Fatal("InnerEnvelope reported no inner transaction")
	}
	focus.AssertFeeBump(t, inner, false)
	focus.AssertSignaturesPresent(t, inner, testSource)

	// On the wrapped envelope the signer assertions pool both signature
	// sets, and a failure names which set each signature came from.
	focus.AssertSignaturesPresent(t, envelope, testSource, testDest)
	focus.AssertSignedBy(t, envelope, testSource, testDest)
}

func TestFeeBumpInnerResultCodeExample(t *testing.T) {
	t.Parallel()

	// The inner transaction failed on its sequence number. The outer
	// result only says the inner transaction failed; the actionable code
	// is the inner one.
	failed := feeBumpExampleResult(
		xdr.TransactionResultCodeTxFeeBumpInnerFailed,
		xdr.TransactionResultCodeTxBadSeq,
	)
	focus.AssertResultCode(t, failed, "tx_fee_bump_inner_failed")
	focus.AssertFeeBumpInnerResultCode(t, failed, "tx_bad_seq")

	// Success wraps the same way.
	succeeded := feeBumpExampleResult(
		xdr.TransactionResultCodeTxFeeBumpInnerSuccess,
		xdr.TransactionResultCodeTxSuccess,
	)
	focus.AssertResultCode(t, succeeded, "tx_fee_bump_inner_success")
	focus.AssertFeeBumpInnerResultCode(t, succeeded, "tx_success")
}
