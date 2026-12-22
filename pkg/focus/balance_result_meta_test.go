package focus_test

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// txMetaV2 builds a TransactionMeta V2 whose operations carry the given
// changes.
func txMetaV2(changes ...[]xdr.LedgerEntryChange) xdr.TransactionMeta {
	meta := xdr.TransactionMeta{V: 2, V2: &xdr.TransactionMetaV2{}}
	for _, c := range changes {
		meta.V2.Operations = append(meta.V2.Operations, xdr.OperationMeta{Changes: c})
	}
	return meta
}

// resultMetaV0 builds a TransactionResultMeta with the given fee and apply
// phase changes.
func resultMetaV0(hash xdr.Hash, fee xdr.LedgerEntryChanges, apply xdr.TransactionMeta) xdr.TransactionResultMeta {
	return xdr.TransactionResultMeta{
		Result:            xdr.TransactionResultPair{TransactionHash: hash, Result: successResult()},
		FeeProcessing:     fee,
		TxApplyProcessing: apply,
	}
}

// resultMetaV1 builds a TransactionResultMetaV1 with the given fee, apply and
// post-apply fee changes.
func resultMetaV1(
	hash xdr.Hash, fee xdr.LedgerEntryChanges, apply xdr.TransactionMeta, post xdr.LedgerEntryChanges,
) xdr.TransactionResultMetaV1 {
	return xdr.TransactionResultMetaV1{
		Result:                   xdr.TransactionResultPair{TransactionHash: hash, Result: successResult()},
		FeeProcessing:            fee,
		TxApplyProcessing:        apply,
		PostTxApplyFeeProcessing: post,
	}
}

// feeAndPaymentPhases builds the account changes a payment with a 100 stroop
// fee produces: 1000 before, 900 after the fee, 800 after the payment.
func feeAndPaymentPhases(t *testing.T) (xdr.LedgerEntryChanges, xdr.TransactionMeta) {
	t.Helper()

	thresholds := xdr.NewThreshold(1, 0, 0, 0)
	fee := xdr.LedgerEntryChanges{
		stateChange(accountEntryValue(t, testSource, 1000, thresholds)),
		updatedChange(accountEntryValue(t, testSource, 900, thresholds)),
	}
	apply := txMetaV2([]xdr.LedgerEntryChange{
		stateChange(accountEntryValue(t, testSource, 900, thresholds)),
		updatedChange(accountEntryValue(t, testSource, 800, thresholds)),
	})
	return fee, apply
}

func TestAssertBalanceChangedIncludesFeesByDefault(t *testing.T) {
	t.Parallel()

	fee, apply := feeAndPaymentPhases(t)
	meta := resultMetaV0(testTxHash(1), fee, apply)

	tests := []struct {
		name string
		opts []focus.Option
		want int64
	}{
		{name: "default includes the fee", want: -200},
		{name: "IncludeFees is the default", opts: []focus.Option{focus.IncludeFees()}, want: -200},
		{name: "ExcludeFees leaves the operations", opts: []focus.Option{focus.ExcludeFees()}, want: -100},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			if !focus.AssertBalanceChanged(tb, meta, testSource, "native", tc.want, tc.opts...) {
				t.Errorf("expected a delta of %d:\n%s", tc.want, tb.Output())
			}
		})
	}
}

func TestAssertBalanceChangedAcceptsResultMetaValueForms(t *testing.T) {
	t.Parallel()

	fee, apply := feeAndPaymentPhases(t)
	meta := resultMetaV0(testTxHash(1), fee, apply)

	encoded, err := xdr.MarshalBase64(meta)
	if err != nil {
		t.Fatalf("encoding the result meta: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("decoding base64: %v", err)
	}

	for _, value := range []focus.Value{meta, &meta, encoded, raw} {
		tb := focustest.New()
		if !focus.AssertBalanceChanged(tb, value, testSource, "native", -200) {
			t.Errorf("%T was not accepted:\n%s", value, tb.Output())
		}
	}
}

func TestAssertBalanceChangedCountsSorobanRefunds(t *testing.T) {
	t.Parallel()

	thresholds := xdr.NewThreshold(1, 0, 0, 0)
	fee := xdr.LedgerEntryChanges{
		stateChange(accountEntryValue(t, testSource, 1000, thresholds)),
		updatedChange(accountEntryValue(t, testSource, 900, thresholds)),
	}
	apply := txMetaV2([]xdr.LedgerEntryChange{
		stateChange(accountEntryValue(t, testSource, 900, thresholds)),
		updatedChange(accountEntryValue(t, testSource, 800, thresholds)),
	})
	// A refundable resource fee of 50 stroops comes back after the apply phase.
	post := xdr.LedgerEntryChanges{
		stateChange(accountEntryValue(t, testSource, 800, thresholds)),
		updatedChange(accountEntryValue(t, testSource, 850, thresholds)),
	}
	meta := resultMetaV1(testTxHash(1), fee, apply, post)
	encoded, err := xdr.MarshalBase64(meta)
	if err != nil {
		t.Fatalf("encoding the result meta: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("decoding base64: %v", err)
	}

	for _, value := range []focus.Value{meta, encoded, raw} {
		tb := focustest.New()
		if !focus.AssertBalanceChanged(tb, value, testSource, "native", -150) {
			t.Fatalf("%T: expected the fee and refund to net out to -150:\n%s", value, tb.Output())
		}

		tb = focustest.New()
		if !focus.AssertBalanceChanged(tb, value, testSource, "native", -100, focus.ExcludeFees()) {
			t.Fatalf("%T: expected ExcludeFees to leave the operations alone:\n%s", value, tb.Output())
		}
	}
}

func TestAssertBalanceChangedFailureNamesThePhase(t *testing.T) {
	t.Parallel()

	fee, apply := feeAndPaymentPhases(t)
	meta := resultMetaV0(testTxHash(1), fee, apply)

	tb := focustest.New()
	if focus.AssertBalanceChanged(tb, meta, testSource, "native", -100) {
		t.Fatal("expected the full delta to differ from the operations-only delta")
	}
	out := tb.Output()
	if !strings.Contains(out, "fee") {
		t.Errorf("failure does not name the fee phase:\n%s", out)
	}
	if !strings.Contains(out, "apply") {
		t.Errorf("failure does not name the apply phase:\n%s", out)
	}
}

func TestAssertBalanceChangeRangeAcceptsResultMeta(t *testing.T) {
	t.Parallel()

	fee, apply := feeAndPaymentPhases(t)
	meta := resultMetaV0(testTxHash(1), fee, apply)

	tb := focustest.New()
	if !focus.AssertBalanceChangeRange(tb, meta, testSource, "native", -250, -150) {
		t.Fatalf("expected the fee to be inside the range:\n%s", tb.Output())
	}

	tb = focustest.New()
	if focus.AssertBalanceChangeRange(tb, meta, testSource, "native", -150, -50) {
		t.Fatal("expected the fee to push the delta outside the range")
	}
}

func TestLedgerEntryAssertionsAcceptResultMeta(t *testing.T) {
	t.Parallel()

	entry := dataLedgerEntryValue(t, testSource, "note", []byte("hello"))
	apply := txMetaV2([]xdr.LedgerEntryChange{createdChange(entry)})
	meta := resultMetaV0(testTxHash(1), nil, apply)

	tb := focustest.New()
	if !focus.AssertEntryCreated(tb, meta, ledgerKeyOf(t, entry)) {
		t.Fatalf("the apply phase's created entry was not seen:\n%s", tb.Output())
	}
}

func TestTxResultMetaAcrossLedgerArms(t *testing.T) {
	t.Parallel()

	hash := testTxHash(9)
	fee, apply := feeAndPaymentPhases(t)
	resultV0 := resultMetaV0(hash, fee, apply)
	resultV1 := resultMetaV1(hash, fee, apply, nil)

	v0 := buildLedgerCloseMeta(t, 0, 23, 1_700_000_000)
	v0.V0.TxProcessing = []xdr.TransactionResultMeta{resultV0}
	v1 := buildLedgerCloseMeta(t, 1, 23, 1_700_000_000)
	v1.V1.TxProcessing = []xdr.TransactionResultMeta{resultV0}
	v2 := buildLedgerCloseMeta(t, 2, 23, 1_700_000_000)
	v2.V2.TxProcessing = []xdr.TransactionResultMetaV1{resultV1}

	for _, tc := range []struct {
		name     string
		ledger   xdr.LedgerCloseMeta
		decodeV1 bool
	}{
		{"V0", v0, false},
		{"V1", v1, false},
		{"V2", v2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			value, err := focus.TxResultMeta(tc.ledger, hash)
			if err != nil {
				t.Fatalf("TxResultMeta: %v", err)
			}

			if tc.decodeV1 {
				var got xdr.TransactionResultMetaV1
				if err := got.UnmarshalBinary(mustDecodeBase64(t, value)); err != nil {
					t.Fatalf("decoding TransactionResultMetaV1: %v", err)
				}
				if len(got.FeeProcessing) != len(resultV1.FeeProcessing) {
					t.Errorf("fee changes = %d, want %d", len(got.FeeProcessing), len(resultV1.FeeProcessing))
				}
				return
			}

			var got xdr.TransactionResultMeta
			if err := got.UnmarshalBinary(mustDecodeBase64(t, value)); err != nil {
				t.Fatalf("decoding TransactionResultMeta: %v", err)
			}
			if len(got.FeeProcessing) != len(resultV0.FeeProcessing) {
				t.Errorf("fee changes = %d, want %d", len(got.FeeProcessing), len(resultV0.FeeProcessing))
			}
		})
	}
}

func mustDecodeBase64(t *testing.T, value focus.Value) []byte {
	t.Helper()

	text, ok := value.(string)
	if !ok {
		t.Fatalf("TxResultMeta returned %T, want base64 XDR", value)
	}
	raw, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		t.Fatalf("decoding base64: %v", err)
	}
	return raw
}
