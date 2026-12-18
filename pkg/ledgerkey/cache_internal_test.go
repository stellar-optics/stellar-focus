package ledgerkey

import (
	"encoding/base64"
	"encoding/binary"
	"sync"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// accountKeyB64 builds the base64 LedgerKeyAccount XDR for account id n.
func accountKeyB64(n uint64) string {
	var raw [40]byte
	// LedgerEntryTypeAccount (0) and PublicKeyTypeEd25519 (0) are both zero.
	binary.BigEndian.PutUint64(raw[8:16], n)
	return base64.StdEncoding.EncodeToString(raw[:])
}

func TestKeyCacheStaysBoundedWithManyDistinctKeys(t *testing.T) {
	decodedKeyCache.setCapacityForTest(8)
	t.Cleanup(func() { decodedKeyCache.setCapacityForTest(defaultCacheCapacity) })

	for i := 0; i < 1_000_000; i++ {
		if _, err := Decode(accountKeyB64(uint64(i))); err != nil {
			t.Fatalf("Decode key %d: %v", i, err)
		}
	}
	if got := CacheLen(); got != 8 {
		t.Fatalf("CacheLen after 1e6 distinct keys = %d, want 8", got)
	}
}

func TestDecodeReturnsDeepCopy(t *testing.T) {
	decodedKeyCache.setCapacityForTest(defaultCacheCapacity)

	encoded := accountKeyB64(42)
	first, err := Decode(encoded)
	if err != nil {
		t.Fatalf("Decode: %v", err)
	}
	if first.Account == nil {
		t.Fatal("decoded account key has no Account arm")
	}
	want := first.Account.AccountId.Address()

	// Mutate the returned union arm's pointer target.
	first.Account.AccountId.Type = xdr.PublicKeyTypePublicKeyTypeEd25519

	second, err := Decode(encoded)
	if err != nil {
		t.Fatalf("Decode second call: %v", err)
	}
	if second.Account == nil || second.Account.AccountId.Address() != want {
		t.Fatalf("cache was corrupted by mutating a returned key: got %+v, want address %s", second.Account, want)
	}
}

func TestCacheLenIsExactUnderConcurrentDecoders(t *testing.T) {
	decodedKeyCache.setCapacityForTest(16)
	t.Cleanup(func() { decodedKeyCache.setCapacityForTest(defaultCacheCapacity) })

	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				key := accountKeyB64(uint64(i))
				if _, err := Decode(key); err != nil {
					t.Errorf("Decode: %v", err)
					return
				}
			}
		}(g)
	}
	wg.Wait()
	if got := CacheLen(); got != 16 {
		t.Fatalf("CacheLen = %d, want 16 (capacity bound, no miscount)", got)
	}
}
