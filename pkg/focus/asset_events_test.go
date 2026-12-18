package focus_test

import (
	"fmt"
	"math/big"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/faketb"
	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

const testNetworkPassphrase = "Test SDF Network ; September 2015"

func mustAssetContractID(t *testing.T, asset xdr.Asset, passphrase string) (xdr.ContractId, string) {
	t.Helper()
	raw, err := asset.ContractID(passphrase)
	if err != nil {
		t.Fatalf("deriving SAC contract id: %v", err)
	}
	cid := xdr.ContractId(raw)
	encoded, err := strkey.Encode(strkey.VersionByteContract, raw[:])
	if err != nil {
		t.Fatalf("encoding SAC contract id: %v", err)
	}
	return cid, encoded
}

func scSymVal(s string) xdr.ScVal {
	sym := xdr.ScSymbol(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}
}

func scStrVal(s string) xdr.ScVal {
	str := xdr.ScString(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvString, Str: &str}
}

func scAddrVal(t *testing.T, addr string) xdr.ScVal {
	t.Helper()
	aid := mustAccountID(t, addr)
	scAddr := xdr.ScAddress{
		Type:      xdr.ScAddressTypeScAddressTypeAccount,
		AccountId: &aid,
	}
	return xdr.ScVal{Type: xdr.ScValTypeScvAddress, Address: &scAddr}
}

func scI128Val(n int64) xdr.ScVal {
	hi := xdr.Int64(0)
	if n < 0 {
		hi = -1
	}
	parts := xdr.Int128Parts{Hi: hi, Lo: xdr.Uint64(n)}
	return xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &parts}
}

func scI128BigVal(n *big.Int) xdr.ScVal {
	u64Mask := new(big.Int).SetUint64(^uint64(0))
	lo := new(big.Int).And(n, u64Mask).Uint64()
	hi := new(big.Int).Rsh(n, 64).Int64()
	parts := xdr.Int128Parts{Hi: xdr.Int64(hi), Lo: xdr.Uint64(lo)}
	return xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &parts}
}

func scMuxedDataMap(amount int64, muxedVal *xdr.ScVal) xdr.ScVal {
	entries := xdr.ScMap{
		{Key: scSymVal("amount"), Val: scI128Val(amount)},
	}
	if muxedVal != nil {
		entries = append(entries, xdr.ScMapEntry{
			Key: scSymVal("to_muxed_id"),
			Val: *muxedVal,
		})
	}
	m := &entries
	return xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &m}
}

func cap67TransferEvent(t *testing.T, cid xdr.ContractId, from, to, assetStr string, data xdr.ScVal) xdr.ContractEvent {
	t.Helper()
	return xdr.ContractEvent{
		Type:       xdr.ContractEventTypeContract,
		ContractId: &cid,
		Body: xdr.ContractEventBody{
			V: 0,
			V0: &xdr.ContractEventV0{
				Topics: []xdr.ScVal{
					scSymVal("transfer"),
					scAddrVal(t, from),
					scAddrVal(t, to),
					scStrVal(assetStr),
				},
				Data: data,
			},
		},
	}
}

func cap67SingleAddrEvent(t *testing.T, cid xdr.ContractId, kind, addr, assetStr string, data xdr.ScVal) xdr.ContractEvent {
	t.Helper()
	return xdr.ContractEvent{
		Type:       xdr.ContractEventTypeContract,
		ContractId: &cid,
		Body: xdr.ContractEventBody{
			V: 0,
			V0: &xdr.ContractEventV0{
				Topics: []xdr.ScVal{
					scSymVal(kind),
					scAddrVal(t, addr),
					scStrVal(assetStr),
				},
				Data: data,
			},
		},
	}
}

func metaV4WithOpEvents(t *testing.T, ops ...[]xdr.ContractEvent) string {
	t.Helper()
	opMetas := make([]xdr.OperationMetaV2, 0, len(ops))
	for _, evs := range ops {
		opMetas = append(opMetas, xdr.OperationMetaV2{Events: evs})
	}
	return mustMarshal(t, xdr.TransactionMeta{
		V: 4,
		V4: &xdr.TransactionMetaV4{
			Operations: opMetas,
		},
	})
}

func TestAssertAssetTransfer(t *testing.T) {
	t.Parallel()

	native := xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}
	xlmCID, xlmContract := mustAssetContractID(t, native, testNetworkPassphrase)
	usdc := creditAsset(t, "USDC")
	usdcCID, usdcContract := mustAssetContractID(t, usdc, testNetworkPassphrase)
	usdcCanonical := usdc.StringCanonical()

	nativeMeta := metaV4WithOpEvents(t, []xdr.ContractEvent{
		cap67TransferEvent(t, xlmCID, testSource, testDest, "native", scI128Val(25_0000000)),
	})

	bigAmt := new(big.Int).Mul(big.NewInt(1_000_000_000_000), big.NewInt(10_000_000))
	bigMeta := metaV4WithOpEvents(t, []xdr.ContractEvent{
		cap67TransferEvent(t, usdcCID, testSource, testDest, usdcCanonical, scI128BigVal(bigAmt)),
	})

	t.Run("classic payment V4 meta with native string", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		ok := focus.AssertAssetTransfer(tb, nativeMeta, focus.TransferEvent{
			From:   testSource,
			To:     testDest,
			Asset:  "native",
			Amount: int64(25_0000000),
		})
		if !ok {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("accepts xdr.Asset and verifies SAC contract ID offline", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		ok := focus.AssertAssetTransfer(tb, nativeMeta, focus.TransferEvent{
			From:   mustAccountID(t, testSource),
			To:     mustAccountID(t, testDest),
			Asset:  native,
			Amount: int64(25_0000000),
		}, focus.WithNetworkPassphrase(testNetworkPassphrase))
		if !ok {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("fails when SAC contract ID mismatches network passphrase", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		ok := focus.AssertAssetTransfer(tb, nativeMeta, focus.TransferEvent{
			From:   testSource,
			To:     testDest,
			Asset:  "native",
			Amount: int64(25_0000000),
		}, focus.WithNetworkPassphrase("Public Global Stellar Network ; September 2015"))
		if ok {
			t.Fatal("assertion passed with mismatched network passphrase")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		if !strings.Contains(msg, "contract=") {
			t.Errorf("failure message missing contract ID:\n%s", msg)
		}
	})

	t.Run("supports explicit ContractID", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		ok := focus.AssertAssetTransfer(tb, bigMeta, focus.TransferEvent{
			ContractID: usdcContract,
			Asset:      usdc,
			Amount:     bigAmt,
		})
		if !ok {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
		if xlmContract == usdcContract {
			t.Fatal("expected distinct SAC contract IDs")
		}
	})

	t.Run("supports big.Int value", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		ok := focus.AssertAssetTransfer(tb, bigMeta, focus.TransferEvent{
			From:   testSource,
			To:     testDest,
			Asset:  usdcCanonical,
			Amount: *bigAmt,
		})
		if !ok {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("failure renders stroops, units, and canonical asset", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		ok := focus.AssertAssetTransfer(tb, nativeMeta, focus.TransferEvent{
			From:   testSource,
			To:     testDest,
			Asset:  "native",
			Amount: int64(10_0000000),
		})
		if ok {
			t.Fatal("assertion passed with wrong amount")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		for _, want := range []string{
			"AssertAssetTransfer",
			"100000000 (10.0000000 XLM)",
			"250000000 (25.0000000 XLM)",
			"asset=native",
		} {
			if !strings.Contains(msg, want) {
				t.Errorf("message missing %q:\n%s", want, msg)
			}
		}
	})

	t.Run("fails clearly on V3 meta", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		if focus.AssertAssetTransfer(tb, metaV3WithTx(t), focus.TransferEvent{}) {
			t.Fatal("assertion passed on V3 meta")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		if !strings.Contains(msg, "TransactionMetaV4") || !strings.Contains(msg, "Protocol 23") {
			t.Errorf("message should explain V4 requirement:\n%s", msg)
		}
	})
}

func TestAssertAssetTransferMuxedDestinations(t *testing.T) {
	t.Parallel()

	native := xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}
	xlmCID, _ := mustAssetContractID(t, native, testNetworkPassphrase)

	muxedU64 := xdr.Uint64(424242)
	u64Val := xdr.ScVal{Type: xdr.ScValTypeScvU64, U64: &muxedU64}
	bytesVal := xdr.ScVal{Type: xdr.ScValTypeScvBytes, Bytes: ptr(xdr.ScBytes([]byte{0xde, 0xad, 0xbe, 0xef}))}
	strVal := scStrVal("memo-text-1")
	voidVal := xdr.ScVal{Type: xdr.ScValTypeScvVoid}

	tests := []struct {
		name      string
		eventData xdr.ScVal
		wantMuxed focus.Value
		wantPass  bool
		wantSub   string
	}{
		{
			name:      "u64 muxed id matches",
			eventData: scMuxedDataMap(50_0000000, &u64Val),
			wantMuxed: uint64(424242),
			wantPass:  true,
		},
		{
			name:      "u64 muxed id mismatch prints value",
			eventData: scMuxedDataMap(50_0000000, &u64Val),
			wantMuxed: uint64(999),
			wantPass:  false,
			wantSub:   "to_muxed_id=424242",
		},
		{
			name:      "bytes muxed id matches",
			eventData: scMuxedDataMap(50_0000000, &bytesVal),
			wantMuxed: []byte{0xde, 0xad, 0xbe, 0xef},
			wantPass:  true,
		},
		{
			name:      "string muxed id matches",
			eventData: scMuxedDataMap(50_0000000, &strVal),
			wantMuxed: "memo-text-1",
			wantPass:  true,
		},
		{
			name:      "void muxed id treated as absent",
			eventData: scMuxedDataMap(50_0000000, &voidVal),
			wantMuxed: nil,
			wantPass:  true,
		},
		{
			name:      "void muxed id fails when caller expects id",
			eventData: scMuxedDataMap(50_0000000, &voidVal),
			wantMuxed: uint64(1),
			wantPass:  false,
			wantSub:   "to_muxed_id=1",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			meta := metaV4WithOpEvents(t, []xdr.ContractEvent{
				cap67TransferEvent(t, xlmCID, testSource, testDest, "native", tc.eventData),
			})
			tb := faketb.New()
			got := focus.AssertAssetTransfer(tb, meta, focus.TransferEvent{
				From:      testSource,
				To:        testDest,
				Asset:     "native",
				Amount:    int64(50_0000000),
				ToMuxedID: tc.wantMuxed,
			})
			if got != tc.wantPass {
				t.Fatalf("got %v, want %v; output:\n%s", got, tc.wantPass, tb.Output())
			}
			if !tc.wantPass && tc.wantSub != "" {
				msg, _ := tb.Message()
				if !strings.Contains(msg, tc.wantSub) {
					t.Errorf("message missing %q:\n%s", tc.wantSub, msg)
				}
			}
		})
	}
}

func TestAssertAssetEventsOrdered(t *testing.T) {
	t.Parallel()

	native := xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}
	xlmCID, _ := mustAssetContractID(t, native, testNetworkPassphrase)
	usdc := creditAsset(t, "USDC")
	usdcCID, _ := mustAssetContractID(t, usdc, testNetworkPassphrase)
	eurc := creditAsset(t, "EURC")
	eurcCID, _ := mustAssetContractID(t, eurc, testNetworkPassphrase)

	// Path payment / DEX trade sequence across operations, plus an unrelated
	// custom contract event that must be ignored.
	meta := metaV4WithOpEvents(t,
		[]xdr.ContractEvent{
			contractEvent(t, "custom_log", 99),
			cap67TransferEvent(t, xlmCID, testSource, testIssuer, "native", scI128Val(100_0000000)),
			cap67SingleAddrEvent(t, usdcCID, "mint", testDest, usdc.StringCanonical(), scI128Val(50_0000000)),
		},
		[]xdr.ContractEvent{
			cap67SingleAddrEvent(t, eurcCID, "burn", testSource, eurc.StringCanonical(), scI128Val(10_0000000)),
			cap67SingleAddrEvent(t, usdcCID, "clawback", testDest, usdc.StringCanonical(), scI128Val(5_0000000)),
		},
	)

	want := []focus.AssetEvent{
		focus.TransferEvent{From: testSource, To: testIssuer, Asset: "native", Amount: int64(100_0000000)},
		focus.MintEvent{To: testDest, Asset: usdc, Amount: int64(50_0000000)},
		focus.BurnEvent{From: testSource, Asset: eurc.StringCanonical(), Amount: int64(10_0000000)},
		focus.ClawbackEvent{From: testDest, Asset: usdc, Amount: int64(5_0000000)},
	}

	t.Run("matches ordered sequence with SAC resolution", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		if !focus.AssertAssetEvents(tb, meta, want, focus.WithNetworkPassphrase(testNetworkPassphrase)) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("fails when order is swapped", func(t *testing.T) {
		t.Parallel()
		swapped := []focus.AssetEvent{want[1], want[0], want[2], want[3]}
		tb := faketb.New()
		if focus.AssertAssetEvents(tb, meta, swapped) {
			t.Fatal("assertion passed with swapped event order")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		for _, wantSub := range []string{
			"AssertAssetEvents: asset event 0 of 4 does not match",
			"actual:   transfer",
			"expected: mint",
		} {
			if !strings.Contains(msg, wantSub) {
				t.Errorf("message missing %q:\n%s", wantSub, msg)
			}
		}
	})

	t.Run("fails when count differs", func(t *testing.T) {
		t.Parallel()
		tb := faketb.New()
		if focus.AssertAssetEvents(tb, meta, want[:2]) {
			t.Fatal("assertion passed with wrong event count")
		}
		msg, _ := tb.Message()
		if !strings.Contains(msg, "meta has 4 asset event(s), want 2") {
			t.Errorf("message missing count mismatch:\n%s", msg)
		}
	})
}

func ExampleAssertAssetTransfer() {
	var t testing.T
	native := xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}
	cidRaw, _ := native.ContractID(testNetworkPassphrase)
	cid := xdr.ContractId(cidRaw)

	var fromID, toID xdr.AccountId
	_ = fromID.SetAddress(testSource)
	_ = toID.SetAddress(testDest)
	fromAddr := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &fromID}
	toAddr := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeAccount, AccountId: &toID}
	sym := xdr.ScSymbol("transfer")
	assetStr := xdr.ScString("native")
	amt := xdr.Int128Parts{Lo: 10_0000000}

	meta := xdr.TransactionMeta{
		V: 4,
		V4: &xdr.TransactionMetaV4{
			Operations: []xdr.OperationMetaV2{{
				Events: []xdr.ContractEvent{{
					Type:       xdr.ContractEventTypeContract,
					ContractId: &cid,
					Body: xdr.ContractEventBody{
						V: 0,
						V0: &xdr.ContractEventV0{
							Topics: []xdr.ScVal{
								{Type: xdr.ScValTypeScvSymbol, Sym: &sym},
								{Type: xdr.ScValTypeScvAddress, Address: &fromAddr},
								{Type: xdr.ScValTypeScvAddress, Address: &toAddr},
								{Type: xdr.ScValTypeScvString, Str: &assetStr},
							},
							Data: xdr.ScVal{Type: xdr.ScValTypeScvI128, I128: &amt},
						},
					},
				}},
			}},
		},
	}

	ok := focus.AssertAssetTransfer(&t, meta, focus.TransferEvent{
		From:   testSource,
		To:     testDest,
		Asset:  "native",
		Amount: int64(10_0000000),
	}, focus.WithNetworkPassphrase(testNetworkPassphrase))
	fmt.Println(ok)
	// Output: true
}
