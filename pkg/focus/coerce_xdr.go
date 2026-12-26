package focus

import (
	"fmt"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// xdrAs reads v as the SDK type T, accepting T and *T directly and every
// other documented Value form — base64, raw bytes, any xdr.* marshaler or a
// *lens.Value — by decoding it as typeName.
//
// It is how an assertion that needs the generated type, not just the lens
// summary, still honours the Value contract: a caller holding a base64
// operation from a fixture passes it as it is.
func xdrAs[T any](v Value, typeName string) (T, error) {
	var zero T
	switch val := v.(type) {
	case *T:
		if val == nil {
			return zero, fmt.Errorf("value is a nil *xdr.%s", typeName)
		}
		return *val, nil
	case T:
		return val, nil
	}
	decoded, err := coerce(v, typeName)
	if err != nil {
		return zero, err
	}
	switch raw := decoded.Raw.(type) {
	case *T:
		return *raw, nil
	case T:
		return raw, nil
	}
	return zero, fmt.Errorf("value is a %s, want a %s", decoded.Type, typeName)
}

// operationFrom reads an operation argument in any Value form and reports a
// test failure when it cannot.
func operationFrom(t TB, assertion string, v Value) (xdr.Operation, bool) {
	t.Helper()
	op, err := xdrAs[xdr.Operation](v, "Operation")
	if err != nil {
		t.Errorf("%s: operation value could not be read: %v", assertion, err)
		return xdr.Operation{}, false
	}
	return op, true
}
