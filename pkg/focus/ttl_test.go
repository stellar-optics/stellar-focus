package focus_test

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/faketb"
	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/ledgerkey"
)

func contractDataEntryAndKey(t *testing.T, contractID string, sym string, durability xdr.ContractDataDurability) (xdr.LedgerKey, xdr.LedgerEntry, xdr.Hash) {
	t.Helper()
	keyB64, err := ledgerkey.ContractData(contractID, sym, durability)
	if err != nil {
		t.Fatalf("building contract data key: %v", err)
	}
	key, err := ledgerkey.Decode(keyB64)
	if err != nil {
		t.Fatalf("decoding contract data key: %v", err)
	}
	entry := xdr.LedgerEntry{
		LastModifiedLedgerSeq: 100,
		Data: xdr.LedgerEntryData{
			Type: xdr.LedgerEntryTypeContractData,
			ContractData: &xdr.ContractDataEntry{
				Contract:   key.ContractData.Contract,
				Key:        key.ContractData.Key,
				Durability: durability,
				Val:        xdr.ScVal{Type: xdr.ScValTypeScvVoid},
			},
		},
	}
	raw, err := key.MarshalBinary()
	if err != nil {
		t.Fatalf("marshaling contract data key: %v", err)
	}
	return key, entry, xdr.Hash(sha256.Sum256(raw))
}

func ttlEntry(keyHash xdr.Hash, liveUntil uint32) xdr.LedgerEntry {
	return xdr.LedgerEntry{
		LastModifiedLedgerSeq: 100,
		Data: xdr.LedgerEntryData{
			Type: xdr.LedgerEntryTypeTtl,
			Ttl: &xdr.TtlEntry{
				KeyHash:            keyHash,
				LiveUntilLedgerSeq: xdr.Uint32(liveUntil),
			},
		},
	}
}

func metaV4WithChanges(t *testing.T, ops ...[]xdr.LedgerEntryChange) string {
	t.Helper()
	opMetas := make([]xdr.OperationMetaV2, 0, len(ops))
	for _, ch := range ops {
		opMetas = append(opMetas, xdr.OperationMetaV2{Changes: ch})
	}
	return mustMarshal(t, xdr.TransactionMeta{
		V: 4,
		V4: &xdr.TransactionMetaV4{
			Operations: opMetas,
		},
	})
}

func TestAssertTTLAssertions(t *testing.T) {
	t.Parallel()

	native := xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}
	_, contractID := mustAssetContractID(t, native, testNetworkPassphrase)
	dataKey, dataEntry, dataHash := contractDataEntryAndKey(t, contractID, "counter", xdr.ContractDataDurabilityPersistent)
	dataKeyB64, err := ledgerkey.Encode(dataKey)
	if err != nil {
		t.Fatalf("encoding key: %v", err)
	}

	var codeHash [32]byte
	copy(codeHash[:], "contract-wasm-hash-for-ttl-test!")
	codeKeyB64, err := ledgerkey.ContractCode(codeHash)
	if err != nil {
		t.Fatalf("building contract code key: %v", err)
	}
	codeKey, err := ledgerkey.Decode(codeKeyB64)
	if err != nil {
		t.Fatalf("decoding contract code key: %v", err)
	}
	codeTTLHash, err := ledgerkey.TTLKeyHash(codeKey)
	if err != nil {
		t.Fatalf("computing code ttl hash: %v", err)
	}

	updatedChanges := []xdr.LedgerEntryChange{
		stateChange(dataEntry),
		stateChange(ttlEntry(dataHash, 4_800_000)),
		updatedChange(ttlEntry(dataHash, 5_000_000)),
		createdChange(ttlEntry(codeTTLHash, 6_000_000)),
	}
	v3Meta := metaV3WithTx(t, updatedChanges)
	v4Meta := metaV4WithChanges(t, updatedChanges)

	for _, metaCase := range []struct {
		name string
		meta string
	}{
		{"V3 meta", v3Meta},
		{"V4 meta", v4Meta},
	} {
		t.Run(metaCase.name, func(t *testing.T) {
			t.Parallel()

			t.Run("AssertTTLExtended updated key", func(t *testing.T) {
				t.Parallel()
				tb := faketb.New()
				if !focus.AssertTTLExtended(tb, metaCase.meta, dataKeyB64, 5_000_000) {
					t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
				}
			})

			t.Run("AssertTTLExtended created key", func(t *testing.T) {
				t.Parallel()
				tb := faketb.New()
				if !focus.AssertTTLExtended(tb, metaCase.meta, codeKey, 6_000_000) {
					t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
				}
			})

			t.Run("AssertTTLAtLeast passes and fails", func(t *testing.T) {
				t.Parallel()
				tb := faketb.New()
				if !focus.AssertTTLAtLeast(tb, metaCase.meta, dataKey, 4_900_000) {
					t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
				}

				failTB := faketb.New()
				if focus.AssertTTLAtLeast(failTB, metaCase.meta, dataKey, 5_100_000) {
					t.Fatal("assertion passed when liveUntil < minLiveUntil")
				}
				msg, _ := failTB.Message()
				for _, want := range []string{
					"AssertTTLAtLeast",
					"live until ledger 5000000, want at least 5100000",
					hex.EncodeToString(dataHash[:]),
					"contract data for",
					"(was 4800000)",
					hex.EncodeToString(codeTTLHash[:]),
				} {
					if !strings.Contains(msg, want) {
						t.Errorf("message missing %q:\n%s", want, msg)
					}
				}
			})

			t.Run("AssertTTLExtendedBy compares before and after", func(t *testing.T) {
				t.Parallel()
				tb := faketb.New()
				if !focus.AssertTTLExtendedBy(tb, metaCase.meta, dataKey, 200_000) {
					t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
				}

				failTB := faketb.New()
				if focus.AssertTTLExtendedBy(failTB, metaCase.meta, dataKey, 100_000) {
					t.Fatal("assertion passed with wrong delta")
				}
				msg, _ := failTB.Message()
				if !strings.Contains(msg, "changed by 200000 ledger(s) (4800000 -> 5000000), want +100000") {
					t.Errorf("message missing delta details:\n%s", msg)
				}

				createdFail := faketb.New()
				if focus.AssertTTLExtendedBy(createdFail, metaCase.meta, codeKey, 100) {
					t.Fatal("assertion passed for created TTL without prior state")
				}
				createdMsg, _ := createdFail.Message()
				if !strings.Contains(createdMsg, "no prior TTL state") {
					t.Errorf("message missing prior state explanation:\n%s", createdMsg)
				}
			})
		})
	}
}

func ExampleAssertTTLExtended() {
	var t testing.T
	native := xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}
	cidRaw, _ := native.ContractID(testNetworkPassphrase)
	var cid xdr.ContractId = cidRaw
	sym := xdr.ScSymbol("counter")
	var key xdr.LedgerKey
	_ = key.SetContractData(
		xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &cid},
		xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym},
		xdr.ContractDataDurabilityPersistent,
	)
	rawKey, _ := key.MarshalBinary()
	keyHash := xdr.Hash(sha256.Sum256(rawKey))

	meta := xdr.TransactionMeta{
		V: 4,
		V4: &xdr.TransactionMetaV4{
			Operations: []xdr.OperationMetaV2{{
				Changes: []xdr.LedgerEntryChange{{
					Type: xdr.LedgerEntryChangeTypeLedgerEntryUpdated,
					Updated: &xdr.LedgerEntry{
						Data: xdr.LedgerEntryData{
							Type: xdr.LedgerEntryTypeTtl,
							Ttl:  &xdr.TtlEntry{KeyHash: keyHash, LiveUntilLedgerSeq: 5_000_000},
						},
					},
				}},
			}},
		},
	}

	fmt.Println(focus.AssertTTLExtended(&t, meta, key, 5_000_000))
	// Output: true
}
