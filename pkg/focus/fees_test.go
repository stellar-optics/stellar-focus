package focus_test

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/faketb"
	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

// buildResultWithFee returns a base64 TransactionResult charged the given fee,
// so tests can vary the one field the fee assertions read.
func buildResultWithFee(t *testing.T, fee int64, code xdr.TransactionResultCode, ops ...xdr.OperationResult) string {
	t.Helper()

	res := xdr.TransactionResult{
		FeeCharged: xdr.Int64(fee),
		Result:     xdr.TransactionResultResult{Code: code},
	}
	if code == xdr.TransactionResultCodeTxFailed || code == xdr.TransactionResultCodeTxSuccess {
		results := ops
		res.Result.Results = &results
	}
	return mustMarshal(t, res)
}

// buildSorobanMetaFees wraps an explicit resource fee breakdown in a V3
// transaction meta.
func buildSorobanMetaFees(t *testing.T, nonRefundable, refundable, rent int64) string {
	t.Helper()

	return mustMarshal(t, xdr.TransactionMeta{
		V: 3,
		V3: &xdr.TransactionMetaV3{
			SorobanMeta: &xdr.SorobanTransactionMeta{
				ReturnValue: xdr.ScVal{Type: xdr.ScValTypeScvVoid},
				Ext: xdr.SorobanTransactionMetaExt{
					V: 1,
					V1: &xdr.SorobanTransactionMetaExtV1{
						TotalNonRefundableResourceFeeCharged: xdr.Int64(nonRefundable),
						TotalRefundableResourceFeeCharged:    xdr.Int64(refundable),
						RentFeeCharged:                       xdr.Int64(rent),
					},
				},
			},
		},
	})
}

func TestAssertConsumedFeeWithin(t *testing.T) {
	t.Parallel()

	failed := buildResultWithFee(t, 35_438, xdr.TransactionResultCodeTxFailed,
		paymentResult(xdr.PaymentResultCodePaymentUnderfunded))

	t.Run("within the ceiling", func(t *testing.T) {
		t.Parallel()

		tb := faketb.New()
		if !focus.AssertConsumedFeeWithin(tb, failed, 40_000) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("exactly on the ceiling", func(t *testing.T) {
		t.Parallel()

		tb := faketb.New()
		if !focus.AssertConsumedFeeWithin(tb, failed, 35_438) {
			t.Errorf("assertion failed on an exactly equal ceiling:\n%s", tb.Output())
		}
	})

	t.Run("over the ceiling reports the overrun", func(t *testing.T) {
		t.Parallel()

		tb := faketb.New()
		if focus.AssertConsumedFeeWithin(tb, failed, 30_000) {
			t.Fatal("assertion passed when the fee was over the ceiling")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		for _, want := range []string{
			"AssertConsumedFeeWithin",
			"fee charged is 35438",
			"want at most 30000",
			"over by 5438",
			"XLM",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("message does not contain %q:\n%s", want, msg)
			}
		}
	})

	t.Run("bad result input", func(t *testing.T) {
		t.Parallel()

		tb := faketb.New()
		if focus.AssertConsumedFeeWithin(tb, nil, 1) {
			t.Fatal("assertion passed for a nil result")
		}
		msg, _ := tb.Message()
		if !strings.Contains(msg, "value could not be read") {
			t.Errorf("message does not describe the input problem:\n%s", msg)
		}
	})
}

func TestAssertRefundFeeEqual(t *testing.T) {
	t.Parallel()

	meta := buildSorobanMetaFees(t, 4_000, 12_345, 1_234)

	t.Run("matching refundable fee", func(t *testing.T) {
		t.Parallel()

		tb := faketb.New()
		if !focus.AssertRefundFeeEqual(tb, meta, 12_345) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("zero refundable fee", func(t *testing.T) {
		t.Parallel()

		tb := faketb.New()
		if !focus.AssertRefundFeeEqual(tb, buildSorobanMetaFees(t, 4_000, 0, 0), 0) {
			t.Errorf("assertion failed for a failed transaction:\n%s", tb.Output())
		}
	})

	t.Run("mismatch shows the whole breakdown", func(t *testing.T) {
		t.Parallel()

		tb := faketb.New()
		if focus.AssertRefundFeeEqual(tb, meta, 10_000) {
			t.Fatal("assertion passed with the wrong refundable fee")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		for _, want := range []string{
			"AssertRefundFeeEqual",
			"refundable resource fee is 12345",
			"want 10000",
			"non-refundable resource fee: 4000",
			"of which rent:             1234",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("message does not contain %q:\n%s", want, msg)
			}
		}
	})
}

func TestAssertRefundFeeEqualMetaProblems(t *testing.T) {
	t.Parallel()

	classic := mustMarshal(t, xdr.TransactionMeta{V: 0, Operations: &[]xdr.OperationMeta{}})
	noExt := mustMarshal(t, xdr.TransactionMeta{
		V: 3,
		V3: &xdr.TransactionMetaV3{
			SorobanMeta: &xdr.SorobanTransactionMeta{
				ReturnValue: xdr.ScVal{Type: xdr.ScValTypeScvVoid},
			},
		},
	})

	tests := []struct {
		name     string
		meta     focus.Value
		contains []string
	}{
		{
			name:     "classic meta has no Soroban section",
			meta:     classic,
			contains: []string{"no Soroban section"},
		},
		{
			name:     "Soroban meta with no fee extension",
			meta:     noExt,
			contains: []string{"no resource fee breakdown"},
		},
		{
			name:     "nil meta",
			meta:     nil,
			contains: []string{"value could not be read"},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := faketb.New()
			if focus.AssertRefundFeeEqual(tb, tc.meta, 1) {
				t.Fatal("assertion passed when it should have failed")
			}
			msg, err := tb.Message()
			if err != nil {
				t.Fatalf("%v", err)
			}
			for _, want := range tc.contains {
				if !strings.Contains(msg, want) {
					t.Errorf("message does not contain %q:\n%s", want, msg)
				}
			}
		})
	}
}

func buildFeeEvent(t *testing.T, stage xdr.TransactionEventStage, account string, amount int64) xdr.TransactionEvent {
	t.Helper()
	native := xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}
	xlmCID, _ := mustAssetContractID(t, native, testNetworkPassphrase)
	return xdr.TransactionEvent{
		Stage: stage,
		Event: xdr.ContractEvent{
			Type:       xdr.ContractEventTypeContract,
			ContractId: &xlmCID,
			Body: xdr.ContractEventBody{
				V: 0,
				V0: &xdr.ContractEventV0{
					Topics: []xdr.ScVal{scSymVal("fee"), scAddrVal(t, account)},
					Data:   scI128Val(amount),
				},
			},
		},
	}
}

func buildV4FeeMeta(t *testing.T, events ...xdr.TransactionEvent) string {
	t.Helper()
	return mustMarshal(t, xdr.TransactionMeta{
		V: 4,
		V4: &xdr.TransactionMetaV4{
			Events: events,
		},
	})
}

func TestAssertFeeEvents(t *testing.T) {
	t.Parallel()

	charge := buildFeeEvent(t, focus.FeeStageBeforeAllTxs, testSource, 1_500_000)
	refund := buildFeeEvent(t, focus.FeeStageAfterTx, testSource, -450_000)
	meta := buildV4FeeMeta(t, charge, refund)

	t.Run("matches charge and refund with stages", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		ok := focus.AssertFeeEvents(tb, meta,
			focus.FeeEvent{Stage: focus.FeeStageBeforeAllTxs, Account: testSource, Amount: 1_500_000},
			focus.FeeEvent{Stage: focus.FeeStageAfterTx, Account: testSource, Amount: -450_000},
		)
		if !ok {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("matches after_all_txs stage and wildcard account", func(t *testing.T) {
		t.Parallel()
		afterAll := buildV4FeeMeta(t,
			buildFeeEvent(t, focus.FeeStageBeforeAllTxs, testSource, 100),
			buildFeeEvent(t, focus.FeeStageAfterAllTxs, testSource, -25),
		)
		tb := faketb.New()
		ok := focus.AssertFeeEvents(tb, afterAll,
			focus.FeeEvent{Stage: focus.FeeStageBeforeAllTxs, Amount: 100},
			focus.FeeEvent{Stage: focus.FeeStageAfterAllTxs, Amount: -25},
		)
		if !ok {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("fails on stage mismatch and names stages", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		ok := focus.AssertFeeEvents(tb, meta,
			focus.FeeEvent{Stage: focus.FeeStageBeforeAllTxs, Account: testSource, Amount: 1_500_000},
			focus.FeeEvent{Stage: focus.FeeStageAfterAllTxs, Account: testSource, Amount: -450_000},
		)
		if ok {
			t.Fatal("assertion passed with wrong stage")
		}
		msg, _ := tb.Message()
		for _, want := range []string{"AssertFeeEvents", "after_tx", "after_all_txs", "-450000 (-0.0450000 XLM)"} {
			if !strings.Contains(msg, want) {
				t.Errorf("message missing %q:\n%s", want, msg)
			}
		}
	})

	t.Run("fails on count mismatch", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		if focus.AssertFeeEvents(tb, meta, focus.FeeEvent{Stage: focus.FeeStageBeforeAllTxs, Amount: 1_500_000}) {
			t.Fatal("assertion passed with wrong count")
		}
		msg, _ := tb.Message()
		if !strings.Contains(msg, "meta has 2 fee event(s), want 1") {
			t.Errorf("message missing count mismatch:\n%s", msg)
		}
	})

	t.Run("fails clearly on V3 meta", func(t *testing.T) {
		t.Parallel()
		v3 := buildSorobanMetaFees(t, 4_000, 12_345, 1_234)
		tb := faketb.New()
		if focus.AssertFeeEvents(tb, v3, focus.FeeEvent{Stage: focus.FeeStageBeforeAllTxs, Amount: 100}) {
			t.Fatal("assertion passed on V3 meta")
		}
		msg, _ := tb.Message()
		if !strings.Contains(msg, "TransactionMetaV3") || !strings.Contains(msg, "Protocol 23") {
			t.Errorf("message should explain Protocol 23 requirement:\n%s", msg)
		}
	})
}

func TestAssertNetFeeCharged(t *testing.T) {
	t.Parallel()

	charge := buildFeeEvent(t, focus.FeeStageBeforeAllTxs, testSource, 1_500_000)
	refund := buildFeeEvent(t, focus.FeeStageAfterTx, testSource, -450_000)
	meta := buildV4FeeMeta(t, charge, refund)

	resultRaw := buildResultWithFee(t, 1_050_000, xdr.TransactionResultCodeTxSuccess)
	var txRes xdr.TransactionResult
	if err := xdr.SafeUnmarshalBase64(resultRaw, &txRes); err != nil {
		t.Fatalf("unmarshaling result: %v", err)
	}

	t.Run("matches TransactionResult.FeeCharged", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		if !focus.AssertNetFeeCharged(tb, meta, int64(txRes.FeeCharged)) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("reports mismatch with fee event breakdown", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		if focus.AssertNetFeeCharged(tb, meta, 1_500_000) {
			t.Fatal("assertion passed with wrong net fee")
		}
		msg, _ := tb.Message()
		for _, want := range []string{
			"AssertNetFeeCharged",
			"1050000 (0.1050000 XLM)",
			"1500000 (0.1500000 XLM)",
			"before_all_txs",
			"after_tx",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("message missing %q:\n%s", want, msg)
			}
		}
	})

	t.Run("fails clearly on V3 meta", func(t *testing.T) {
		t.Parallel()
		v3 := buildSorobanMetaFees(t, 4_000, 12_345, 1_234)
		tb := faketb.New()
		if focus.AssertNetFeeCharged(tb, v3, 12_345) {
			t.Fatal("assertion passed on V3 meta")
		}
		msg, _ := tb.Message()
		if !strings.Contains(msg, "TransactionMetaV3") || !strings.Contains(msg, "Protocol 23") {
			t.Errorf("message should explain Protocol 23 requirement:\n%s", msg)
		}
	})
}
