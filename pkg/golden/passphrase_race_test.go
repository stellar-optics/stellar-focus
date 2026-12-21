package golden_test

import (
	"sync"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// TestKnownPassphrasesMapConcurrentReaders exercises KnownPassphrasesMap and
// PassphraseFor under -race with many concurrent readers. Before #492,
// KnownPassphrases was an exported mutable map read directly by callers
// with no synchronization. The accessor returns a defensive copy on every
// call, so concurrent readers never share state and cannot race.
func TestKnownPassphrasesMapConcurrentReaders(t *testing.T) {
	t.Parallel()

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			m := golden.KnownPassphrasesMap()
			m["mutated"] = "value" // mutating the copy must not affect other readers
		}()
		go func() {
			defer wg.Done()
			_ = golden.PassphraseFor("testnet")
		}()
	}
	wg.Wait()

	if _, ok := golden.KnownPassphrasesMap()["mutated"]; ok {
		t.Fatal("mutating a copy returned by KnownPassphrasesMap() leaked into the package map")
	}
}
