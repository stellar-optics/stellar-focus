package focus

import (
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

func TestLedgerKeyCacheControls(t *testing.T) {
	key := xdr.LedgerKey{
		Type:    xdr.LedgerEntryTypeAccount,
		Account: &xdr.LedgerKeyAccount{AccountId: xdr.MustAddress("GBRPYHIL2CI3FNQ4BXLFMNDLFJUNPU2HY3ZMFSHONUCEOASW7QC7OX2H")},
	}
	b64, err := xdr.MarshalBase64(key)
	if err != nil {
		t.Fatal(err)
	}

	ClearLedgerKeyCache()
	if n := LedgerKeyCacheLen(); n != 0 {
		t.Fatalf("after clear: %d cached keys, want 0", n)
	}
	if _, err := coerceLedgerKey(b64); err != nil {
		t.Fatal(err)
	}
	if n := LedgerKeyCacheLen(); n != 1 {
		t.Fatalf("after one decode: %d cached keys, want 1", n)
	}
	got, err := coerceLedgerKey(b64)
	if err != nil || got.Account == nil || !got.Account.AccountId.Equals(key.Account.AccountId) {
		t.Fatalf("cached decode = %+v, %v; want the same account key", got, err)
	}
	ClearLedgerKeyCache()
	if n := LedgerKeyCacheLen(); n != 0 {
		t.Fatalf("after second clear: %d cached keys, want 0", n)
	}
}
