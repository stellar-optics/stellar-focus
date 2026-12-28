package focus_test

import (
	"testing"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// sep41ApproveEvent builds a synthetic SEP-41 "approve" event:
// topics ["approve", from, spender], data {amount, live_until_ledger}.
func sep41ApproveEvent(t *testing.T, cid xdr.ContractId, from, spender string, amount int64, liveUntil uint32) xdr.ContractEvent {
	t.Helper()
	liveUntilVal := xdr.Uint32(liveUntil)
	entries := xdr.ScMap{
		{Key: scSymVal("amount"), Val: scI128Val(amount)},
		{Key: scSymVal("live_until_ledger"), Val: xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: &liveUntilVal}},
	}
	m := &entries
	data := xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &m}
	return xdr.ContractEvent{
		Type:       xdr.ContractEventTypeContract,
		ContractId: &cid,
		Body: xdr.ContractEventBody{
			V: 0,
			V0: &xdr.ContractEventV0{
				Topics: []xdr.ScVal{
					scSymVal("approve"),
					scAddrVal(t, from),
					scAddrVal(t, spender),
				},
				Data: data,
			},
		},
	}
}

func sep41SynthContractID() xdr.ContractId {
	var cid xdr.ContractId
	cid[0] = 0x42
	return cid
}

func TestAssertSEP41Transfer(t *testing.T) {
	cid := sep41SynthContractID()
	meta := metaV4WithOpEvents(t, []xdr.ContractEvent{
		cap67TransferEvent(t, cid, testDest, "native", scMuxedDataMap(nil)),
	})
	if !focus.AssertSEP41Transfer(t, meta, focus.TransferEvent{To: testDest}) {
		t.Fatal("expected the transfer event to match")
	}
	rec := focustest.New()
	if focus.AssertSEP41Transfer(rec, meta, focus.TransferEvent{To: testIssuer}) {
		t.Fatal("expected the transfer event not to match an unrelated destination")
	}
	if !rec.Failed() {
		t.Fatal("expected a recorded failure")
	}
}

func TestAssertSEP41Mint(t *testing.T) {
	cid := sep41SynthContractID()
	meta := metaV4WithOpEvents(t, []xdr.ContractEvent{
		cap67SingleAddrEvent(t, cid, "mint", testDest, "native", scMuxedDataMap(nil)),
	})
	if !focus.AssertSEP41Mint(t, meta, focus.MintEvent{To: testDest}) {
		t.Fatal("expected the mint event to match")
	}
}

func TestAssertSEP41Burn(t *testing.T) {
	cid := sep41SynthContractID()
	meta := metaV4WithOpEvents(t, []xdr.ContractEvent{
		cap67SingleAddrEvent(t, cid, "burn", testSource, "native", scMuxedDataMap(nil)),
	})
	if !focus.AssertSEP41Burn(t, meta, focus.BurnEvent{From: testSource}) {
		t.Fatal("expected the burn event to match")
	}
}

func TestAssertSEP41Approve(t *testing.T) {
	cid := sep41SynthContractID()
	meta := metaV4WithOpEvents(t, []xdr.ContractEvent{
		sep41ApproveEvent(t, cid, testSource, testDest, 25_0000000, 1000),
	})
	if !focus.AssertSEP41Approve(t, meta, focus.ApproveEvent{
		From: testSource, Spender: testDest, Amount: int64(25_0000000), LiveUntilLedger: uint32(1000),
	}) {
		t.Fatal("expected the approve event to match")
	}

	rec := focustest.New()
	if focus.AssertSEP41Approve(rec, meta, focus.ApproveEvent{Amount: int64(1)}) {
		t.Fatal("expected a wrong amount not to match")
	}
	if !rec.Failed() {
		t.Fatal("expected a recorded failure")
	}

	rec2 := focustest.New()
	if focus.AssertSEP41Approve(rec2, meta, focus.ApproveEvent{Spender: testIssuer}) {
		t.Fatal("expected a wrong spender not to match")
	}
	if !rec2.Failed() {
		t.Fatal("expected a recorded failure")
	}
}

func TestAssertSEP41Conservation(t *testing.T) {
	cid := sep41SynthContractID()

	meta := metaV4WithOpEvents(t,
		[]xdr.ContractEvent{cap67SingleAddrEvent(t, cid, "mint", testDest, "native", scMuxedDataMap(nil))},
		[]xdr.ContractEvent{cap67TransferEvent(t, cid, testIssuer, "native", scMuxedDataMap(nil))},
	)

	contractID, err := strkey.Encode(strkey.VersionByteContract, cid[:])
	if err != nil {
		t.Fatalf("encoding contract id: %v", err)
	}

	// Mint contributes +50_0000000 (scMuxedDataMap's fixed amount); the
	// transfer nets to zero, so supply changed by exactly the mint amount.
	if !focus.AssertSEP41Conservation(t, meta, contractID, int64(50_0000000)) {
		t.Fatal("expected conservation to hold for the minted amount")
	}

	rec := focustest.New()
	if focus.AssertSEP41Conservation(rec, meta, contractID, int64(1)) {
		t.Fatal("expected a mismatched supply delta to fail")
	}
	if !rec.Failed() {
		t.Fatal("expected a recorded failure")
	}

	rec2 := focustest.New()
	if focus.AssertSEP41Conservation(rec2, meta, "unused-contract", int64(0)) {
		t.Fatal("expected a contract with no events to fail")
	}
	if !rec2.Failed() {
		t.Fatal("expected a recorded failure")
	}
}
