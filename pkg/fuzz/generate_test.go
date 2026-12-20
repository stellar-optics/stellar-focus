package fuzz_test

import (
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/fuzz"
)

// roundTrip marshals a value and unmarshals it into a fresh zero value of
// the same type, failing the test if either step errors.
func roundTrip[T interface {
	MarshalBinary() ([]byte, error)
	UnmarshalBinary([]byte) error
}](t *testing.T, name string, v T, fresh func() T) {
	t.Helper()
	raw, err := v.MarshalBinary()
	if err != nil {
		t.Fatalf("%s: marshal: %v", name, err)
	}
	got := fresh()
	if err := got.UnmarshalBinary(raw); err != nil {
		t.Fatalf("%s: unmarshal: %v\nraw: %x", name, err, raw)
	}
}

// TestGeneratorsRoundTrip is issue #506's acceptance criterion: every
// generator must produce XDR that marshals and unmarshals back out, across
// many seeds rather than just one.
func TestGeneratorsRoundTrip(t *testing.T) {
	for seed := int64(0); seed < 200; seed++ {
		g := fuzz.NewGenerator(seed)

		asset := g.Asset()
		roundTrip(t, "Asset", &asset, func() *xdr.Asset { return new(xdr.Asset) })

		account := g.AccountID()
		roundTrip(t, "AccountID", &account, func() *xdr.AccountId { return new(xdr.AccountId) })

		muxed := g.MuxedAccount()
		roundTrip(t, "MuxedAccount", &muxed, func() *xdr.MuxedAccount { return new(xdr.MuxedAccount) })

		op := g.Operation()
		roundTrip(t, "Operation", &op, func() *xdr.Operation { return new(xdr.Operation) })

		tx := g.Transaction()
		roundTrip(t, "Transaction", &tx, func() *xdr.Transaction { return new(xdr.Transaction) })

		val := g.ScVal()
		roundTrip(t, "ScVal", &val, func() *xdr.ScVal { return new(xdr.ScVal) })
	}
}

// TestGeneratorsAreDeterministic confirms a Generator seeded the same way
// produces the same sequence of values, so a failing property test can be
// reproduced from the seed alone.
func TestGeneratorsAreDeterministic(t *testing.T) {
	a := fuzz.NewGenerator(42)
	b := fuzz.NewGenerator(42)

	for i := 0; i < 20; i++ {
		x, errX := a.Transaction().MarshalBinary()
		y, errY := b.Transaction().MarshalBinary()
		if errX != nil || errY != nil {
			t.Fatalf("marshal: %v / %v", errX, errY)
		}
		if string(x) != string(y) {
			t.Fatalf("iteration %d: same seed produced different transactions", i)
		}
	}
}

// TestAssetMixesEveryType confirms Asset does not degenerate into always
// returning native, which would make it useless as a property-test input for
// code that branches on asset type.
func TestAssetMixesEveryType(t *testing.T) {
	g := fuzz.NewGenerator(7)
	seen := map[xdr.AssetType]bool{}
	for i := 0; i < 200; i++ {
		seen[g.Asset().Type] = true
	}
	for _, want := range []xdr.AssetType{
		xdr.AssetTypeAssetTypeNative,
		xdr.AssetTypeAssetTypeCreditAlphanum4,
		xdr.AssetTypeAssetTypeCreditAlphanum12,
	} {
		if !seen[want] {
			t.Errorf("200 assets never produced type %s", want)
		}
	}
}
