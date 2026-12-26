package focus_test

import (
	"fmt"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

// ExampleAssertConsumedFeeWithin shows checking the fee a transaction was
// actually charged, as recorded in its result, against a ceiling in
// stroops.
func ExampleAssertConsumedFeeWithin() {
	results := []xdr.OperationResult{}
	result := xdr.TransactionResult{
		FeeCharged: 35_438,
		Result: xdr.TransactionResultResult{
			Code:    xdr.TransactionResultCodeTxSuccess,
			Results: &results,
		},
	}
	raw, err := xdr.MarshalBase64(result)
	if err != nil {
		fmt.Println("marshal error:", err)
		return
	}

	withinCeiling := func(limit int64) bool {
		err := focus.Check(func(tb focus.TB) bool {
			return focus.AssertConsumedFeeWithin(tb, raw, limit)
		})
		return err == nil
	}
	fmt.Println(withinCeiling(40_000))
	fmt.Println(withinCeiling(30_000))
	// Output:
	// true
	// false
}

// ExampleAssertAccountFlags shows checking the set and clear flag masks on a
// SetOptions operation.
func ExampleAssertAccountFlags() {
	setFlags := xdr.Uint32(xdr.AccountFlagsAuthRequiredFlag)
	clearFlags := xdr.Uint32(xdr.AccountFlagsAuthClawbackEnabledFlag)
	op := xdr.Operation{Body: xdr.OperationBody{
		Type: xdr.OperationTypeSetOptions,
		SetOptionsOp: &xdr.SetOptionsOp{
			SetFlags:   &setFlags,
			ClearFlags: &clearFlags,
		},
	}}

	check := func(wantSet, wantClear xdr.AccountFlags) bool {
		err := focus.Check(func(tb focus.TB) bool {
			return focus.AssertAccountFlags(tb, op, wantSet, wantClear)
		})
		return err == nil
	}
	fmt.Println(check(xdr.AccountFlagsAuthRequiredFlag, xdr.AccountFlagsAuthClawbackEnabledFlag))
	fmt.Println(check(xdr.AccountFlagsAuthRequiredFlag, 0))
	// Output:
	// true
	// false
}
