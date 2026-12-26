package focus_test

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

func TestAssertLiquidityPoolDepositOperation(t *testing.T) {
	var poolID xdr.PoolId
	poolID[0] = 1
	deposit := xdr.LiquidityPoolDepositOp{
		LiquidityPoolId: poolID,
		MaxAmountA:      12_345_678,
		MaxAmountB:      9_000_000,
		MinPrice:        xdr.Price{N: 1, D: 2},
		MaxPrice:        xdr.Price{N: 2, D: 3},
	}
	body, err := xdr.NewOperationBody(xdr.OperationTypeLiquidityPoolDeposit, deposit)
	if err != nil {
		t.Fatal(err)
	}
	op := xdr.Operation{Body: body}
	if !focus.AssertLiquidityPoolDeposit(focustest.New(), op, poolID, deposit.MaxAmountA, deposit.MaxAmountB, deposit.MinPrice, deposit.MaxPrice) {
		t.Fatal("matching deposit failed")
	}

	tb := focustest.New()
	if focus.AssertLiquidityPoolDeposit(tb, op, poolID, 1, deposit.MaxAmountB, xdr.Price{N: 3, D: 4}, deposit.MaxPrice) {
		t.Fatal("mismatched deposit passed")
	}
	for _, want := range []string{"maxAmountA", "stroops", "minPrice", "1/2", "3/4"} {
		if !strings.Contains(tb.Output(), want) {
			t.Errorf("failure %q does not mention %q", tb.Output(), want)
		}
	}
}
