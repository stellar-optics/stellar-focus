package focus_test

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// pathPaymentStrictSendOpWithPath is pathPaymentStrictSendOp with an
// intermediate hop through btcAsset, for tests that need a non-empty path.
const btcAsset = "BTC:" + testIssuer

func pathPaymentStrictSendOpWithPath(t *testing.T) xdr.Operation {
	t.Helper()
	op := pathPaymentStrictSendOp(t)
	op.Body.PathPaymentStrictSendOp.Path = []xdr.Asset{creditAsset(t, "BTC")}
	return op
}

func pathPaymentStrictReceiveOpWithPath(t *testing.T) xdr.Operation {
	t.Helper()
	op := pathPaymentStrictReceiveOp(t)
	op.Body.PathPaymentStrictReceiveOp.Path = []xdr.Asset{creditAsset(t, "BTC")}
	return op
}

func TestAssertPathPaymentStrictSend(t *testing.T) {
	t.Parallel()

	// pathPaymentStrictSendOp (helpers_test.go): sends 100 USDC, dest min 50
	// XLM, destination testDest, no path.
	env := buildEnvelope(t, pathPaymentStrictSendOpWithPath(t))

	t.Run("matches", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if !focus.AssertPathPaymentStrictSend(tb, env, 0,
			usdc, 100_0000000, testDest, "native", 50_0000000, []string{btcAsset}) {
			t.Errorf("AssertPathPaymentStrictSend() = false, want true; errors: %v", tb.Errors)
		}
	})

	t.Run("wrong send amount reports send amount", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertPathPaymentStrictSend(tb, env, 0,
			usdc, 1, testDest, "native", 50_0000000, []string{btcAsset}) {
			t.Error("AssertPathPaymentStrictSend() = true, want false")
		}
		if len(tb.Errors) != 1 || !strings.Contains(tb.Errors[0], "send amount") {
			t.Errorf("errors = %v, want one mentioning send amount", tb.Errors)
		}
	})

	t.Run("wrong dest min reports destination minimum", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertPathPaymentStrictSend(tb, env, 0,
			usdc, 100_0000000, testDest, "native", 1, []string{btcAsset}) {
			t.Error("AssertPathPaymentStrictSend() = true, want false")
		}
		if len(tb.Errors) != 1 || !strings.Contains(tb.Errors[0], "destination minimum") {
			t.Errorf("errors = %v, want one mentioning destination minimum", tb.Errors)
		}
	})

	t.Run("wrong path reports path", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertPathPaymentStrictSend(tb, env, 0,
			usdc, 100_0000000, testDest, "native", 50_0000000, nil) {
			t.Error("AssertPathPaymentStrictSend() = true, want false")
		}
		if len(tb.Errors) != 1 || !strings.Contains(tb.Errors[0], "path is") {
			t.Errorf("errors = %v, want one mentioning path", tb.Errors)
		}
	})

	t.Run("wrong operation type", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		paymentEnv := buildEnvelope(t, paymentOp(t, 100))
		if focus.AssertPathPaymentStrictSend(tb, paymentEnv, 0,
			usdc, 100_0000000, testDest, "native", 50_0000000, nil) {
			t.Error("AssertPathPaymentStrictSend() = true, want false")
		}
	})
}

func TestAssertPathPaymentStrictReceive(t *testing.T) {
	t.Parallel()

	// pathPaymentStrictReceiveOp (helpers_test.go): send max 100 XLM, delivers
	// 50 USDC, destination testDest, no path.
	env := buildEnvelope(t, pathPaymentStrictReceiveOpWithPath(t))

	t.Run("matches", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if !focus.AssertPathPaymentStrictReceive(tb, env, 0,
			"native", 100_0000000, testDest, usdc, 50_0000000, []string{btcAsset}) {
			t.Errorf("AssertPathPaymentStrictReceive() = false, want true; errors: %v", tb.Errors)
		}
	})

	t.Run("wrong dest amount reports destination amount", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertPathPaymentStrictReceive(tb, env, 0,
			"native", 100_0000000, testDest, usdc, 1, []string{btcAsset}) {
			t.Error("AssertPathPaymentStrictReceive() = true, want false")
		}
		if len(tb.Errors) != 1 || !strings.Contains(tb.Errors[0], "destination amount") {
			t.Errorf("errors = %v, want one mentioning destination amount", tb.Errors)
		}
	})

	t.Run("wrong send max reports send maximum", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertPathPaymentStrictReceive(tb, env, 0,
			"native", 1, testDest, usdc, 50_0000000, []string{btcAsset}) {
			t.Error("AssertPathPaymentStrictReceive() = true, want false")
		}
		if len(tb.Errors) != 1 || !strings.Contains(tb.Errors[0], "send maximum") {
			t.Errorf("errors = %v, want one mentioning send maximum", tb.Errors)
		}
	})

	t.Run("wrong destination fails", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertPathPaymentStrictReceive(tb, env, 0,
			"native", 100_0000000, testSource, usdc, 50_0000000, []string{btcAsset}) {
			t.Error("AssertPathPaymentStrictReceive() = true, want false")
		}
	})
}

// simplePaymentDestination returns a valid, arbitrary AccountId for the
// Destination field a SimplePaymentResult requires to encode.
func simplePaymentDestination() xdr.AccountId {
	var aid xdr.AccountId
	if err := aid.SetAddress(testDest); err != nil {
		panic(err)
	}
	return aid
}

// pathPaymentStrictSendResultOp builds a successful strict-send path payment
// result that delivered destAmount of the native asset.
func pathPaymentStrictSendResultOp(destAmount int64) xdr.OperationResult {
	return xdr.OperationResult{
		Code: xdr.OperationResultCodeOpInner,
		Tr: &xdr.OperationResultTr{
			Type: xdr.OperationTypePathPaymentStrictSend,
			PathPaymentStrictSendResult: &xdr.PathPaymentStrictSendResult{
				Code: xdr.PathPaymentStrictSendResultCodePathPaymentStrictSendSuccess,
				Success: &xdr.PathPaymentStrictSendResultSuccess{
					Last: xdr.SimplePaymentResult{
						Destination: simplePaymentDestination(),
						Asset:       xdr.Asset{Type: xdr.AssetTypeAssetTypeNative},
						Amount:      xdr.Int64(destAmount),
					},
				},
			},
		},
	}
}

// pathPaymentStrictSendFailedOp builds a failed strict-send path payment result.
func pathPaymentStrictSendFailedOp(code xdr.PathPaymentStrictSendResultCode) xdr.OperationResult {
	return xdr.OperationResult{
		Code: xdr.OperationResultCodeOpInner,
		Tr: &xdr.OperationResultTr{
			Type:                        xdr.OperationTypePathPaymentStrictSend,
			PathPaymentStrictSendResult: &xdr.PathPaymentStrictSendResult{Code: code},
		},
	}
}

// pathPaymentStrictReceiveResultOp builds a successful strict-receive path
// payment result that actually sent sendAmount.
func pathPaymentStrictReceiveResultOp(sendAmount int64) xdr.OperationResult {
	return xdr.OperationResult{
		Code: xdr.OperationResultCodeOpInner,
		Tr: &xdr.OperationResultTr{
			Type: xdr.OperationTypePathPaymentStrictReceive,
			PathPaymentStrictReceiveResult: &xdr.PathPaymentStrictReceiveResult{
				Code: xdr.PathPaymentStrictReceiveResultCodePathPaymentStrictReceiveSuccess,
				Success: &xdr.PathPaymentStrictReceiveResultSuccess{
					Last: xdr.SimplePaymentResult{
						Destination: simplePaymentDestination(),
						Asset:       xdr.Asset{Type: xdr.AssetTypeAssetTypeNative},
						Amount:      xdr.Int64(sendAmount),
					},
				},
			},
		},
	}
}

func TestAssertPathPaymentStrictSendResult(t *testing.T) {
	t.Parallel()

	t.Run("success matches delivered amount", func(t *testing.T) {
		t.Parallel()
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess, pathPaymentStrictSendResultOp(99_5000000))
		tb := focustest.New()
		if !focus.AssertPathPaymentStrictSendResult(tb, result, 0, 99_5000000) {
			t.Errorf("AssertPathPaymentStrictSendResult() = false, want true; errors: %v", tb.Errors)
		}
	})

	t.Run("wrong delivered amount fails", func(t *testing.T) {
		t.Parallel()
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess, pathPaymentStrictSendResultOp(99_5000000))
		tb := focustest.New()
		if focus.AssertPathPaymentStrictSendResult(tb, result, 0, 1) {
			t.Error("AssertPathPaymentStrictSendResult() = true, want false")
		}
	})

	t.Run("failed operation reports failure rather than a delivered amount", func(t *testing.T) {
		t.Parallel()
		result := buildResult(t, xdr.TransactionResultCodeTxFailed,
			pathPaymentStrictSendFailedOp(xdr.PathPaymentStrictSendResultCodePathPaymentStrictSendTooFewOffers))
		tb := focustest.New()
		if focus.AssertPathPaymentStrictSendResult(tb, result, 0, 1) {
			t.Error("AssertPathPaymentStrictSendResult() = true, want false")
		}
		if len(tb.Errors) != 1 {
			t.Fatalf("errors = %v, want exactly one", tb.Errors)
		}

		// The same failure is also visible through the existing, generic
		// result assertions -- this is what the acceptance criteria mean by
		// "failure result codes covered": nothing path-payment specific is
		// needed to see them.
		tb2 := focustest.New()
		if !focus.AssertOperationFailed(tb2, result, 0, "path_payment_strict_send_too_few_offers") {
			t.Errorf("AssertOperationFailed() = false, want true; errors: %v", tb2.Errors)
		}
	})
}

func TestAssertPathPaymentStrictReceiveResult(t *testing.T) {
	t.Parallel()

	t.Run("success matches actual send amount", func(t *testing.T) {
		t.Parallel()
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess, pathPaymentStrictReceiveResultOp(104_2000000))
		tb := focustest.New()
		if !focus.AssertPathPaymentStrictReceiveResult(tb, result, 0, 104_2000000) {
			t.Errorf("AssertPathPaymentStrictReceiveResult() = false, want true; errors: %v", tb.Errors)
		}
	})

	t.Run("wrong send amount fails", func(t *testing.T) {
		t.Parallel()
		result := buildResult(t, xdr.TransactionResultCodeTxSuccess, pathPaymentStrictReceiveResultOp(104_2000000))
		tb := focustest.New()
		if focus.AssertPathPaymentStrictReceiveResult(tb, result, 0, 1) {
			t.Error("AssertPathPaymentStrictReceiveResult() = true, want false")
		}
	})

	t.Run("failed operation reports failure rather than a send amount", func(t *testing.T) {
		t.Parallel()
		failedOp := xdr.OperationResult{
			Code: xdr.OperationResultCodeOpInner,
			Tr: &xdr.OperationResultTr{
				Type: xdr.OperationTypePathPaymentStrictReceive,
				PathPaymentStrictReceiveResult: &xdr.PathPaymentStrictReceiveResult{
					Code: xdr.PathPaymentStrictReceiveResultCodePathPaymentStrictReceiveUnderfunded,
				},
			},
		}
		result := buildResult(t, xdr.TransactionResultCodeTxFailed, failedOp)
		tb := focustest.New()
		if focus.AssertPathPaymentStrictReceiveResult(tb, result, 0, 1) {
			t.Error("AssertPathPaymentStrictReceiveResult() = true, want false")
		}
		if len(tb.Errors) != 1 {
			t.Fatalf("errors = %v, want exactly one", tb.Errors)
		}

		tb2 := focustest.New()
		if !focus.AssertOperationFailed(tb2, result, 0, "path_payment_strict_receive_underfunded") {
			t.Errorf("AssertOperationFailed() = false, want true; errors: %v", tb2.Errors)
		}
	})
}
