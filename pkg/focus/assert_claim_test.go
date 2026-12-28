package focus_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

func claimClaimableBalanceResult(code xdr.ClaimClaimableBalanceResultCode) xdr.OperationResult {
	return xdr.OperationResult{
		Code: xdr.OperationResultCodeOpInner,
		Tr: &xdr.OperationResultTr{
			Type:                        xdr.OperationTypeClaimClaimableBalance,
			ClaimClaimableBalanceResult: &xdr.ClaimClaimableBalanceResult{Code: code},
		},
	}
}

func decodeEnvelope(t *testing.T, encoded string) xdr.TransactionEnvelope {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	var env xdr.TransactionEnvelope
	if err := env.UnmarshalBinary(raw); err != nil {
		t.Fatal(err)
	}
	return env
}

func decodeMetaXDR(t *testing.T, encoded string) xdr.TransactionMeta {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	var meta xdr.TransactionMeta
	if err := meta.UnmarshalBinary(raw); err != nil {
		t.Fatal(err)
	}
	return meta
}

func TestAssertClaimClaimableBalance_Success(t *testing.T) {
	id := claimableBalanceIDValue(1)
	env := decodeEnvelope(t, buildEnvelope(t, claimClaimableBalanceOp(t)))
	result := buildResult(t, xdr.TransactionResultCodeTxSuccess,
		claimClaimableBalanceResult(xdr.ClaimClaimableBalanceResultCodeClaimClaimableBalanceSuccess))

	entry := claimableBalanceEntryValue(t, id, 100_0000000)
	meta := decodeMetaXDR(t, metaV2(t, []xdr.LedgerEntryChange{removedChange(ledgerKeyOf(t, entry))}))

	tb := focustest.New()
	if !focus.AssertClaimClaimableBalance(tb, env, meta, result, 0, id, testSource,
		"claim_claimable_balance_success") {
		t.Fatalf("expected success claim to pass: %s", tb.Output())
	}
}

func TestAssertClaimClaimableBalance_WrongBalance(t *testing.T) {
	other := otherClaimableBalanceID()
	env := decodeEnvelope(t, buildEnvelope(t, claimClaimableBalanceOp(t)))
	result := buildResult(t, xdr.TransactionResultCodeTxSuccess,
		claimClaimableBalanceResult(xdr.ClaimClaimableBalanceResultCodeClaimClaimableBalanceSuccess))

	tb := focustest.New()
	if focus.AssertClaimClaimableBalance(tb, env, xdr.TransactionMeta{}, result, 0, other, testSource,
		"claim_claimable_balance_success") {
		t.Fatal("expected balance id mismatch to fail")
	}
	if !strings.Contains(tb.Output(), "claims balance") {
		t.Errorf("balance id mismatch failure was unclear: %s", tb.Output())
	}
}

func TestAssertClaimClaimableBalance_WrongClaimant(t *testing.T) {
	id := claimableBalanceIDValue(1)
	env := decodeEnvelope(t, buildEnvelope(t, claimClaimableBalanceOp(t)))
	result := buildResult(t, xdr.TransactionResultCodeTxSuccess,
		claimClaimableBalanceResult(xdr.ClaimClaimableBalanceResultCodeClaimClaimableBalanceSuccess))

	tb := focustest.New()
	if focus.AssertClaimClaimableBalance(tb, env, xdr.TransactionMeta{}, result, 0, id, testDest,
		"claim_claimable_balance_success") {
		t.Fatal("expected claimant mismatch to fail")
	}
	if !strings.Contains(tb.Output(), "submitted by") {
		t.Errorf("claimant mismatch failure was unclear: %s", tb.Output())
	}
}

func TestAssertClaimClaimableBalance_FailureCode(t *testing.T) {
	id := claimableBalanceIDValue(1)
	env := decodeEnvelope(t, buildEnvelope(t, claimClaimableBalanceOp(t)))
	result := buildResult(t, xdr.TransactionResultCodeTxFailed,
		claimClaimableBalanceResult(xdr.ClaimClaimableBalanceResultCodeClaimClaimableBalanceDoesNotExist))

	tb := focustest.New()
	if !focus.AssertClaimClaimableBalance(tb, env, xdr.TransactionMeta{}, result, 0, id, testSource,
		"claim_claimable_balance_does_not_exist") {
		t.Fatalf("expected matching failure code to pass: %s", tb.Output())
	}

	tb = focustest.New()
	if focus.AssertClaimClaimableBalance(tb, env, xdr.TransactionMeta{}, result, 0, id, testSource,
		"claim_claimable_balance_success") {
		t.Fatal("expected result code mismatch to fail")
	}
	if !strings.Contains(tb.Output(), "claim result is") {
		t.Errorf("result code mismatch failure was unclear: %s", tb.Output())
	}
}

func TestAssertClaimClaimableBalance_SuccessButBalanceNotRemoved(t *testing.T) {
	id := claimableBalanceIDValue(1)
	env := decodeEnvelope(t, buildEnvelope(t, claimClaimableBalanceOp(t)))
	result := buildResult(t, xdr.TransactionResultCodeTxSuccess,
		claimClaimableBalanceResult(xdr.ClaimClaimableBalanceResultCodeClaimClaimableBalanceSuccess))

	emptyMeta := decodeMetaXDR(t, metaV2(t))

	tb := focustest.New()
	if focus.AssertClaimClaimableBalance(tb, env, emptyMeta, result, 0, id, testSource,
		"claim_claimable_balance_success") {
		t.Fatal("expected missing ledger removal to fail")
	}
	if !strings.Contains(tb.Output(), "was not removed") {
		t.Errorf("missing-removal failure was unclear: %s", tb.Output())
	}
}

// TestClaimableBalanceLifecycle demonstrates and tests the full
// create -> claim lifecycle spanning two transactions, as
// AssertClaimableBalanceCreated and AssertClaimClaimableBalance are meant to
// be used together.
func TestClaimableBalanceLifecycle(t *testing.T) {
	id := claimableBalanceIDValue(1)

	// Transaction 1: create the balance.
	entry := claimableBalanceEntryValue(t, id, 100_0000000)
	createMeta := decodeMetaXDR(t, metaV2(t, []xdr.LedgerEntryChange{createdChange(entry)}))

	createResult := xdr.OperationResult{
		Code: xdr.OperationResultCodeOpInner,
		Tr: &xdr.OperationResultTr{
			Type: xdr.OperationTypeCreateClaimableBalance,
			CreateClaimableBalanceResult: &xdr.CreateClaimableBalanceResult{
				Code:      xdr.CreateClaimableBalanceResultCodeCreateClaimableBalanceSuccess,
				BalanceId: &id,
			},
		},
	}

	tb := focustest.New()
	if !focus.AssertClaimableBalanceCreated(tb, createMeta, testDest, 100_0000000) {
		t.Fatalf("creation leg of lifecycle failed: %s", tb.Output())
	}
	if !focus.AssertClaimableBalanceID(tb, createResult, id) {
		t.Fatalf("balance id assertion failed: %s", tb.Output())
	}

	// Transaction 2: claim the balance.
	claimEnv := decodeEnvelope(t, buildEnvelope(t, claimClaimableBalanceOp(t)))
	claimResult := buildResult(t, xdr.TransactionResultCodeTxSuccess,
		claimClaimableBalanceResult(xdr.ClaimClaimableBalanceResultCodeClaimClaimableBalanceSuccess))
	claimMeta := decodeMetaXDR(t, metaV2(t, []xdr.LedgerEntryChange{removedChange(ledgerKeyOf(t, entry))}))

	if !focus.AssertClaimClaimableBalance(tb, claimEnv, claimMeta, claimResult, 0, id, testSource,
		"claim_claimable_balance_success") {
		t.Fatalf("claim leg of lifecycle failed: %s", tb.Output())
	}
}
