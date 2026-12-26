package ledgerkey_test

import (
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/ledgerkey"
)

func TestOffer(t *testing.T) {
	t.Parallel()

	encoded, err := ledgerkey.Offer(testAccount, 42)
	if err != nil {
		t.Fatalf("Offer: %v", err)
	}

	key := decodeKey(t, encoded)
	if key.Type != xdr.LedgerEntryTypeOffer {
		t.Fatalf("key type = %s, want Offer", key.Type)
	}
	offer, ok := key.GetOffer()
	if !ok {
		t.Fatal("offer key carries no offer arm")
	}
	if offer.SellerId.Address() != testAccount {
		t.Errorf("seller = %q, want %q", offer.SellerId.Address(), testAccount)
	}
	if int64(offer.OfferId) != 42 {
		t.Errorf("offer id = %d, want 42", offer.OfferId)
	}

	// Round trip: decode then re-encode produces the same canonical XDR.
	reencoded, err := ledgerkey.Encode(key)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if reencoded != encoded {
		t.Errorf("round trip mismatch: got %q, want %q", reencoded, encoded)
	}
}

func TestOffer_InvalidAccount(t *testing.T) {
	t.Parallel()

	if _, err := ledgerkey.Offer("not-an-account", 1); err == nil {
		t.Fatal("expected an error for an invalid account address")
	}
}

func TestData(t *testing.T) {
	t.Parallel()

	encoded, err := ledgerkey.Data(testAccount, "config")
	if err != nil {
		t.Fatalf("Data: %v", err)
	}

	key := decodeKey(t, encoded)
	if key.Type != xdr.LedgerEntryTypeData {
		t.Fatalf("key type = %s, want Data", key.Type)
	}
	data, ok := key.GetData()
	if !ok {
		t.Fatal("data key carries no data arm")
	}
	if data.AccountId.Address() != testAccount {
		t.Errorf("account = %q, want %q", data.AccountId.Address(), testAccount)
	}
	if string(data.DataName) != "config" {
		t.Errorf("name = %q, want %q", data.DataName, "config")
	}

	reencoded, err := ledgerkey.Encode(key)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if reencoded != encoded {
		t.Errorf("round trip mismatch: got %q, want %q", reencoded, encoded)
	}
}

func TestData_NameTooLong(t *testing.T) {
	t.Parallel()

	if _, err := ledgerkey.Data(testAccount, strings.Repeat("x", 65)); err == nil {
		t.Fatal("expected an error for a name longer than 64 bytes")
	}
}

func TestData_InvalidAccount(t *testing.T) {
	t.Parallel()

	if _, err := ledgerkey.Data("not-an-account", "config"); err == nil {
		t.Fatal("expected an error for an invalid account address")
	}
}

func TestClaimableBalance(t *testing.T) {
	t.Parallel()

	hash := xdr.Hash{}
	for i := range hash {
		hash[i] = byte(i)
	}
	want := xdr.ClaimableBalanceId{
		Type: xdr.ClaimableBalanceIdTypeClaimableBalanceIdTypeV0,
		V0:   &hash,
	}
	strkeyAddr, err := want.EncodeToStrkey()
	if err != nil {
		t.Fatalf("EncodeToStrkey: %v", err)
	}
	hexHash := hex.EncodeToString(hash[:])

	tests := []struct {
		name string
		id   any
	}{
		{"xdr.ClaimableBalanceId", want},
		{"strkey", strkeyAddr},
		{"hex", hexHash},
		{"hex with 0x prefix", "0x" + hexHash},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			encoded, err := ledgerkey.ClaimableBalance(tc.id)
			if err != nil {
				t.Fatalf("ClaimableBalance: %v", err)
			}

			key := decodeKey(t, encoded)
			if key.Type != xdr.LedgerEntryTypeClaimableBalance {
				t.Fatalf("key type = %s, want ClaimableBalance", key.Type)
			}
			cb, ok := key.GetClaimableBalance()
			if !ok {
				t.Fatal("claimable balance key carries no claimable balance arm")
			}
			if cb.BalanceId.Type != want.Type || cb.BalanceId.V0 == nil || *cb.BalanceId.V0 != hash {
				t.Errorf("balance id = %+v, want %+v", cb.BalanceId, want)
			}

			reencoded, err := ledgerkey.Encode(key)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if reencoded != encoded {
				t.Errorf("round trip mismatch: got %q, want %q", reencoded, encoded)
			}
		})
	}
}

func TestClaimableBalance_InvalidInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		id   any
	}{
		{"garbage string", "not-a-valid-id"},
		{"wrong length hex", "abcd"},
		{"unsupported type", 42},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ledgerkey.ClaimableBalance(tc.id); err == nil {
				t.Fatalf("expected an error for %v", tc.id)
			}
		})
	}
}

func TestLiquidityPool(t *testing.T) {
	t.Parallel()

	var poolID xdr.PoolId
	for i := range poolID {
		poolID[i] = byte(i)
	}
	hexID := hex.EncodeToString(poolID[:])

	tests := []struct {
		name string
		id   any
	}{
		{"xdr.PoolId", poolID},
		{"hex", hexID},
		{"hex with 0x prefix", "0x" + hexID},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			encoded, err := ledgerkey.LiquidityPool(tc.id)
			if err != nil {
				t.Fatalf("LiquidityPool: %v", err)
			}

			key := decodeKey(t, encoded)
			if key.Type != xdr.LedgerEntryTypeLiquidityPool {
				t.Fatalf("key type = %s, want LiquidityPool", key.Type)
			}
			pool, ok := key.GetLiquidityPool()
			if !ok {
				t.Fatal("liquidity pool key carries no liquidity pool arm")
			}
			if pool.LiquidityPoolId != poolID {
				t.Errorf("pool id = %x, want %x", pool.LiquidityPoolId, poolID)
			}

			reencoded, err := ledgerkey.Encode(key)
			if err != nil {
				t.Fatalf("Encode: %v", err)
			}
			if reencoded != encoded {
				t.Errorf("round trip mismatch: got %q, want %q", reencoded, encoded)
			}
		})
	}
}

func TestLiquidityPool_InvalidInput(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		id   any
	}{
		{"wrong length hex", "abcd"},
		{"not hex", "zzzz"},
		{"unsupported type", 42},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if _, err := ledgerkey.LiquidityPool(tc.id); err == nil {
				t.Fatalf("expected an error for %v", tc.id)
			}
		})
	}
}
