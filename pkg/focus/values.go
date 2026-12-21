package focus

import (
	"github.com/stellar/go-stellar-sdk/xdr"
)

// Operation returns the operation at index in a transaction, for the
// assertions that take an xdr.Operation rather than an envelope:
//
//	focus.AssertInvokeHostFunctionArgs(t, focus.Operation(t, tx, 0), contract, "mint", nil)
//
// For a fee-bump envelope the operations are the inner transaction's. An
// envelope that cannot be read, or an index it does not have, is reported
// through t and gives the zero Operation.
func Operation(t TB, envelope Value, index int) xdr.Operation {
	t.Helper()
	op, ok := operationAt(t, "Operation", envelope, index)
	if !ok {
		return xdr.Operation{}
	}
	return op
}

// ScVal builds a Soroban value from the form a test would write it in, for the
// assertions that compare whole values:
//
//	focus.ScVal(t, "GABC…")      // an address, for any strkey G… or C…
//	focus.ScVal(t, "transfer")   // a symbol
//	focus.ScVal(t, uint32(7))    // the integer arm matching the Go type
//	focus.ScVal(t, "AAAACgAA…")  // exactly the value in the base64 XDR
//
// A value that cannot be converted is reported through t and gives a void.
func ScVal(t TB, v Value) xdr.ScVal {
	t.Helper()

	out := xdr.ScVal{Type: xdr.ScValTypeScvVoid}
	guard(t, "ScVal", func() {
		value, err := constructorValue(v)
		if err != nil {
			t.Errorf("ScVal: %v", err)
			return
		}
		out = value
	})
	return out
}
