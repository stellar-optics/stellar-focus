package capture_test

import (
	"sync"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

// TestDefaultEndpointsMapConcurrentReaders exercises DefaultEndpointsMap and
// DefaultHorizonEndpointsMap under -race with many concurrent readers. Before
// #492, DefaultEndpoints/DefaultHorizonEndpoints were exported mutable maps
// read directly by callers with no synchronization; a concurrent mutator
// would race with these reads ("fatal error: concurrent map read and map
// write"). The accessors return a defensive copy on every call, so
// concurrent readers never share state and cannot race with each other.
func TestDefaultEndpointsMapConcurrentReaders(t *testing.T) {
	t.Parallel()

	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			m := capture.DefaultEndpointsMap()
			m["mutated"] = "value" // mutating the copy must not affect other readers
		}()
		go func() {
			defer wg.Done()
			_ = capture.DefaultHorizonEndpointsMap()
		}()
	}
	wg.Wait()

	if _, ok := capture.DefaultEndpointsMap()["mutated"]; ok {
		t.Fatal("mutating a copy returned by DefaultEndpointsMap() leaked into the package map")
	}
}
