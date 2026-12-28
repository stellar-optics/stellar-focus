package focus_test

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// accountMergeOp builds an AccountMerge operation merging into dest.
func accountMergeOpTo(tb testing.TB, dest string) xdr.Operation {
	tb.Helper()
	destMuxed := mustMuxed(tb, dest)
	return xdr.Operation{Body: xdr.OperationBody{
		Type:        xdr.OperationTypeAccountMerge,
		Destination: &destMuxed,
	}}
}

// accountMergeResultOp builds one operation result for AccountMerge.
func accountMergeResultOp(code xdr.AccountMergeResultCode, balance int64) xdr.OperationResult {
	res := &xdr.AccountMergeResult{Code: code}
	if code == xdr.AccountMergeResultCodeAccountMergeSuccess {
		b := xdr.Int64(balance)
		res.SourceAccountBalance = &b
	}
	return xdr.OperationResult{
		Code: xdr.OperationResultCodeOpInner,
		Tr: &xdr.OperationResultTr{
			Type:               xdr.OperationTypeAccountMerge,
			AccountMergeResult: res,
		},
	}
}

// bumpSequenceOp builds a BumpSequence operation asking for bumpTo.
func bumpSequenceOpTo(bumpTo int64) xdr.Operation {
	return xdr.Operation{Body: xdr.OperationBody{
		Type:           xdr.OperationTypeBumpSequence,
		BumpSequenceOp: &xdr.BumpSequenceOp{BumpTo: xdr.SequenceNumber(bumpTo)},
	}}
}

// bumpSequenceResultOp builds one operation result for BumpSequence.
func bumpSequenceResultOp(code xdr.BumpSequenceResultCode) xdr.OperationResult {
	return xdr.OperationResult{
		Code: xdr.OperationResultCodeOpInner,
		Tr: &xdr.OperationResultTr{
			Type:          xdr.OperationTypeBumpSequence,
			BumpSeqResult: &xdr.BumpSequenceResult{Code: code},
		},
	}
}

func TestAssertAccountMerge(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		env := buildEnvelope(t, accountMergeOpTo(t, testDest))
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess, accountMergeResultOp(
			xdr.AccountMergeResultCodeAccountMergeSuccess, 5000))

		tb := focustest.New()
		if !focus.AssertAccountMerge(tb, env, result, 0, testDest, 5000) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("wrong destination", func(t *testing.T) {
		t.Parallel()
		env := buildEnvelope(t, accountMergeOpTo(t, testIssuer))
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess, accountMergeResultOp(
			xdr.AccountMergeResultCodeAccountMergeSuccess, 5000))

		tb := focustest.New()
		if focus.AssertAccountMerge(tb, env, result, 0, testDest, 5000) {
			t.Fatal("assertion passed with the wrong destination")
		}
		if !strings.Contains(tb.Output(), "destination is") {
			t.Errorf("message does not describe the destination mismatch:\n%s", tb.Output())
		}
	})

	t.Run("wrong balance", func(t *testing.T) {
		t.Parallel()
		env := buildEnvelope(t, accountMergeOpTo(t, testDest))
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess, accountMergeResultOp(
			xdr.AccountMergeResultCodeAccountMergeSuccess, 5000))

		tb := focustest.New()
		if focus.AssertAccountMerge(tb, env, result, 0, testDest, 9999) {
			t.Fatal("assertion passed with the wrong balance")
		}
		if !strings.Contains(tb.Output(), "source balance moved is 5000, want 9999") {
			t.Errorf("message does not describe the balance mismatch:\n%s", tb.Output())
		}
	})

	t.Run("each failure code", func(t *testing.T) {
		t.Parallel()
		codes := []xdr.AccountMergeResultCode{
			xdr.AccountMergeResultCodeAccountMergeMalformed,
			xdr.AccountMergeResultCodeAccountMergeNoAccount,
			xdr.AccountMergeResultCodeAccountMergeImmutableSet,
			xdr.AccountMergeResultCodeAccountMergeHasSubEntries,
			xdr.AccountMergeResultCodeAccountMergeSeqnumTooFar,
			xdr.AccountMergeResultCodeAccountMergeDestFull,
			xdr.AccountMergeResultCodeAccountMergeIsSponsor,
		}
		for _, code := range codes {
			t.Run(code.String(), func(t *testing.T) {
				t.Parallel()
				env := buildEnvelope(t, accountMergeOpTo(t, testDest))
				result := buildResult(t, xdr.TransactionResultCodeTxFailed, accountMergeResultOp(code, 0))

				tb := focustest.New()
				// A failed merge moved no balance: wantSourceBalance 0 matches.
				if !focus.AssertAccountMerge(tb, env, result, 0, testDest, 0) {
					t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
				}
			})
		}
	})

	t.Run("rejects a non-AccountMerge operation", func(t *testing.T) {
		t.Parallel()
		env := buildEnvelope(t, paymentOp(t, 100))
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess, paymentResult(xdr.PaymentResultCodePaymentSuccess))

		tb := focustest.New()
		if focus.AssertAccountMerge(tb, env, result, 0, testDest, 0) {
			t.Fatal("assertion passed for a payment operation")
		}
		if !strings.Contains(tb.Output(), "want AccountMerge") {
			t.Errorf("message does not identify the expected operation:\n%s", tb.Output())
		}
	})
}

func TestAssertAccountMergeMeta(t *testing.T) {
	t.Parallel()

	t.Run("source account entry removed", func(t *testing.T) {
		t.Parallel()
		entry := accountEntryValue(t, testSource, 0, xdr.NewThreshold(1, 0, 0, 0))
		meta := metaV2(t, []xdr.LedgerEntryChange{removedChange(ledgerKeyOf(t, entry))})

		tb := focustest.New()
		if !focus.AssertAccountMergeMeta(tb, meta, testSource) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("account entry only updated, not removed", func(t *testing.T) {
		t.Parallel()
		entry := accountEntryValue(t, testSource, 100, xdr.NewThreshold(1, 0, 0, 0))
		meta := metaV2(t, []xdr.LedgerEntryChange{updatedChange(entry)})

		tb := focustest.New()
		if focus.AssertAccountMergeMeta(tb, meta, testSource) {
			t.Fatal("assertion passed when the account was only updated")
		}
		if !strings.Contains(tb.Output(), "want it removed") {
			t.Errorf("message does not describe the mismatch:\n%s", tb.Output())
		}
	})

	t.Run("no change for the account at all", func(t *testing.T) {
		t.Parallel()
		meta := metaV2(t, nil)

		tb := focustest.New()
		if focus.AssertAccountMergeMeta(tb, meta, testSource) {
			t.Fatal("assertion passed with no account entry change")
		}
		if !strings.Contains(tb.Output(), "carries no account entry change") {
			t.Errorf("message does not describe the missing change:\n%s", tb.Output())
		}
	})
}

func TestAssertBumpSequence(t *testing.T) {
	t.Parallel()

	t.Run("success", func(t *testing.T) {
		t.Parallel()
		env := buildEnvelope(t, bumpSequenceOpTo(100))
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess,
			bumpSequenceResultOp(xdr.BumpSequenceResultCodeBumpSequenceSuccess))

		tb := focustest.New()
		if !focus.AssertBumpSequence(tb, env, result, 0, 100, "bump_sequence_success") {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("bad sequence failure", func(t *testing.T) {
		t.Parallel()
		env := buildEnvelope(t, bumpSequenceOpTo(100))
		result := buildResult(t, xdr.TransactionResultCodeTxFailed,
			bumpSequenceResultOp(xdr.BumpSequenceResultCodeBumpSequenceBadSeq))

		tb := focustest.New()
		if !focus.AssertBumpSequence(tb, env, result, 0, 100, "bump_sequence_bad_seq") {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("wrong bump-to value", func(t *testing.T) {
		t.Parallel()
		env := buildEnvelope(t, bumpSequenceOpTo(150))
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess,
			bumpSequenceResultOp(xdr.BumpSequenceResultCodeBumpSequenceSuccess))

		tb := focustest.New()
		if focus.AssertBumpSequence(tb, env, result, 0, 200, "") {
			t.Fatal("assertion passed with the wrong bump-to value")
		}
		if !strings.Contains(tb.Output(), "asks to bump to 150, want 200") {
			t.Errorf("message does not describe the mismatch:\n%s", tb.Output())
		}
	})

	t.Run("wrong result code", func(t *testing.T) {
		t.Parallel()
		env := buildEnvelope(t, bumpSequenceOpTo(100))
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess,
			bumpSequenceResultOp(xdr.BumpSequenceResultCodeBumpSequenceSuccess))

		tb := focustest.New()
		if focus.AssertBumpSequence(tb, env, result, 0, 100, "bump_sequence_bad_seq") {
			t.Fatal("assertion passed with the wrong result code")
		}
	})

	t.Run("empty wantCode skips the result-code check", func(t *testing.T) {
		t.Parallel()
		env := buildEnvelope(t, bumpSequenceOpTo(100))
		result := buildResult(t, xdr.TransactionResultCodeTxFailed,
			bumpSequenceResultOp(xdr.BumpSequenceResultCodeBumpSequenceBadSeq))

		tb := focustest.New()
		if !focus.AssertBumpSequence(tb, env, result, 0, 100, "") {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("rejects a non-BumpSequence operation", func(t *testing.T) {
		t.Parallel()
		env := buildEnvelope(t, paymentOp(t, 100))
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess, paymentResult(xdr.PaymentResultCodePaymentSuccess))

		tb := focustest.New()
		if focus.AssertBumpSequence(tb, env, result, 0, 100, "") {
			t.Fatal("assertion passed for a payment operation")
		}
		if !strings.Contains(tb.Output(), "want BumpSequence") {
			t.Errorf("message does not identify the expected operation:\n%s", tb.Output())
		}
	})
}

func TestAssertBumpSequenceMeta(t *testing.T) {
	t.Parallel()

	t.Run("sequence number updated", func(t *testing.T) {
		t.Parallel()
		entry := accountEntryValue(t, testSource, 100, xdr.NewThreshold(1, 0, 0, 0))
		entry.Data.Account.SeqNum = 100
		meta := metaV2(t, []xdr.LedgerEntryChange{updatedChange(entry)})

		tb := focustest.New()
		if !focus.AssertBumpSequenceMeta(tb, meta, testSource, 100) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("wrong sequence number", func(t *testing.T) {
		t.Parallel()
		entry := accountEntryValue(t, testSource, 100, xdr.NewThreshold(1, 0, 0, 0))
		entry.Data.Account.SeqNum = 50
		meta := metaV2(t, []xdr.LedgerEntryChange{updatedChange(entry)})

		tb := focustest.New()
		if focus.AssertBumpSequenceMeta(tb, meta, testSource, 100) {
			t.Fatal("assertion passed with the wrong sequence number")
		}
		if !strings.Contains(tb.Output(), "sequence number is 50, want 100") {
			t.Errorf("message does not describe the mismatch:\n%s", tb.Output())
		}
	})
}
