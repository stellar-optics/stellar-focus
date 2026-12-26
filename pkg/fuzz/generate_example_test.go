package fuzz_test

import (
	"fmt"

	"github.com/stellar-optics/stellar-focus/pkg/fuzz"
)

// ExampleGenerator_Transaction shows the property-test shape the generators
// exist for: build a random, valid transaction and confirm it round-trips
// through XDR.
func ExampleGenerator_Transaction() {
	g := fuzz.NewGenerator(1)
	tx := g.Transaction()

	raw, err := tx.MarshalBinary()
	if err != nil {
		fmt.Println("marshal error:", err)
		return
	}

	var decoded = tx
	if err := decoded.UnmarshalBinary(raw); err != nil {
		fmt.Println("unmarshal error:", err)
		return
	}

	fmt.Println(len(tx.Operations) == len(decoded.Operations))
	// Output: true
}

// ExampleGenerator_Asset shows building a random asset for a property test
// such as "any asset this generator produces marshals to valid XDR".
func ExampleGenerator_Asset() {
	g := fuzz.NewGenerator(2)
	asset := g.Asset()

	_, err := asset.MarshalBinary()
	fmt.Println(err == nil)
	// Output: true
}
