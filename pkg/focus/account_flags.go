package focus

import "github.com/stellar/go-stellar-sdk/xdr"

// AssertAccountFlags checks the set and clear flag masks on a SetOptions
// operation.
func AssertAccountFlags(
	t TB, op Value, wantSet xdr.AccountFlags, wantClear xdr.AccountFlags, opts ...Option,
) bool {
	t.Helper()
	const assertion = "AssertAccountFlags"
	operation, decoded := operationFrom(t, assertion, op)
	if !decoded {
		return false
	}
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	if operation.Body.Type != xdr.OperationTypeSetOptions || operation.Body.SetOptionsOp == nil {
		t.Errorf("%s: operation is %s, want SetOptions",
			name, operationTypeName(operation.Body.Type))
		return false
	}

	var gotSet, gotClear uint32
	if operation.Body.SetOptionsOp.SetFlags != nil {
		gotSet = uint32(*operation.Body.SetOptionsOp.SetFlags)
	}
	if operation.Body.SetOptionsOp.ClearFlags != nil {
		gotClear = uint32(*operation.Body.SetOptionsOp.ClearFlags)
	}
	if gotSet == uint32(wantSet) && gotClear == uint32(wantClear) {
		return true
	}

	t.Errorf("%s: want set: [%s], got set: [%s]; want clear: [%s], got clear: [%s]",
		name,
		DescribeAccountFlags(uint32(wantSet)), DescribeAccountFlags(gotSet),
		DescribeAccountFlags(uint32(wantClear)), DescribeAccountFlags(gotClear))
	return false
}
