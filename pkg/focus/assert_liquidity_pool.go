package focus

import (
	"github.com/stellar/go-stellar-sdk/xdr"
)

// AssertLiquidityPoolWithdraw checks a LiquidityPoolWithdrawOp operation
// directly: the pool it withdraws from, the pool shares it burns, and the
// minimum amounts of each reserve asset it will accept in return.
//
// op accepts the operation in any Value form — an xdr.Operation, base64 XDR,
// raw bytes or a decoded *lens.Value — and poolID the pool as hex, an
// xdr.PoolId, a pool-share asset or the pool's LedgerKey.
//
// This reads the operation as submitted, not the ledger's record of what the
// protocol actually paid out — for that, see AssertLiquidityPoolWithdrawal,
// which measures the movement in the meta.
func AssertLiquidityPoolWithdraw(
	t TB, op Value, poolID Value, shares xdr.Int64, minA, minB xdr.Int64, opts ...Option,
) bool {
	t.Helper()
	const assertion = "AssertLiquidityPoolWithdraw"
	operation, decoded := operationFrom(t, assertion, op)
	if !decoded {
		return false
	}
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	if operation.Body.Type != xdr.OperationTypeLiquidityPoolWithdraw || operation.Body.LiquidityPoolWithdrawOp == nil {
		t.Errorf("%s: operation is %s, want LiquidityPoolWithdraw",
			name, operationTypeName(operation.Body.Type))
		return false
	}
	withdraw := operation.Body.LiquidityPoolWithdrawOp

	wantPool, ok := resolvePoolID(t, name, poolID)
	if !ok {
		return false
	}
	if gotPool := describePoolID(withdraw.LiquidityPoolId); gotPool != wantPool {
		t.Errorf("%s: operation withdraws from pool %s, want %s",
			name, shortenID(gotPool), shortenID(wantPool))
		return false
	}

	var diffs []fieldDifference
	if withdraw.Amount != shares {
		diffs = append(diffs, fieldDifference{
			field: "shares",
			want:  amountStroops(shares, ""),
			got:   amountStroops(withdraw.Amount, ""),
		})
	}
	if withdraw.MinAmountA != minA {
		diffs = append(diffs, fieldDifference{
			field: "minAmountA",
			want:  amountStroops(minA, ""),
			got:   amountStroops(withdraw.MinAmountA, ""),
		})
	}
	if withdraw.MinAmountB != minB {
		diffs = append(diffs, fieldDifference{
			field: "minAmountB",
			want:  amountStroops(minB, ""),
			got:   amountStroops(withdraw.MinAmountB, ""),
		})
	}
	if len(diffs) == 0 {
		return true
	}

	t.Errorf("%s: withdrawal from pool %s does not match\n\n%s",
		name, shortenID(wantPool), indent(renderFieldDiffs(diffs)))
	return false
}
