package focus

import "github.com/stellar-optics/stellar-xdr-lens/pkg/lens"

// This file exposes internals to the external focus_test package. It is
// compiled only with the tests, so none of these names are part of the
// library's API or appear in its documentation.

// Coerce is the decode step every assertion runs its inputs through.
func Coerce(v Value, typeName string) (*lens.Value, error) {
	return coerce(v, typeName)
}

// LensDecode decodes payload exactly as focus's assertions do.
func LensDecode(payload string) (*lens.Value, error) {
	return lens.Decode(payload)
}

// LensDiff diffs two decoded values exactly as focus's assertions do.
func LensDiff(want, got *lens.Value) (*lens.DiffResult, error) {
	return lens.Diff(want, got)
}

// ClearLedgerKeyCache empties the ledger key memoization caches, so a
// benchmark can measure the cold path.
func ClearLedgerKeyCache() {
	ledgerKeyCache.clear()
	resolvedKeyCache.clear()
}

// LedgerKeyCacheLen reports how many keys the ledger key cache holds.
func LedgerKeyCacheLen() int {
	return ledgerKeyCache.length()
}
