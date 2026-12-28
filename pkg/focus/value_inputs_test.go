package focus_test

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// TestAssertionsAcceptBase64 covers the assertions that used to take a
// concrete SDK type: each must now accept the same value as base64 XDR, raw
// bytes and a pointer, as the focus.Value contract promises.
func TestAssertionsAcceptBase64(t *testing.T) {
	t.Parallel()

	forms := func(t *testing.T, v any) map[string]focus.Value {
		t.Helper()
		b64 := mustMarshal(t, v)
		raw, err := base64.StdEncoding.DecodeString(b64)
		if err != nil {
			t.Fatal(err)
		}
		return map[string]focus.Value{"base64": b64, "raw bytes": raw}
	}

	pool := poolIDValue(0x7a)
	withdraw := withdrawOp(pool)
	wasm := []byte("\x00asm fake wasm bytecode for a test fixture")
	upload := uploadWasmOperation(wasm)
	lcm := buildLedgerCloseMeta(t, 0, 23, 1_700_000_000)
	var hash xdr.Hash
	for i := range hash {
		hash[i] = byte(i)
	}
	result := claimableBalanceSuccessResult(hash)
	balanceID := testClaimableBalanceID()
	entry := claimableBalanceEntryValue(t, balanceID, 500_0000000)
	clawbackMeta := metaV2(t, []xdr.LedgerEntryChange{stateChange(entry), removedChange(ledgerKeyOf(t, entry))})
	setFlags := xdr.Uint32(xdr.AccountFlagsAuthRequiredFlag)
	setOptions := xdr.Operation{Body: xdr.OperationBody{
		Type:         xdr.OperationTypeSetOptions,
		SetOptionsOp: &xdr.SetOptionsOp{SetFlags: &setFlags},
	}}

	checks := map[string]struct {
		value any
		call  func(tb *focustest.TB, v focus.Value) bool
	}{
		"AssertLiquidityPoolWithdraw": {withdraw, func(tb *focustest.TB, v focus.Value) bool {
			return focus.AssertLiquidityPoolWithdraw(tb, v, hex.EncodeToString(pool[:]), 70, 100, 200)
		}},
		"AssertContractWasmHash": {upload, func(tb *focustest.TB, v focus.Value) bool {
			return focus.AssertContractWasmHash(tb, v, sha256.Sum256(wasm))
		}},
		"AssertLedgerCloseMetaProtocol": {lcm, func(tb *focustest.TB, v focus.Value) bool {
			return focus.AssertLedgerCloseMetaProtocol(tb, v, 23)
		}},
		"AssertLedgerCloseTime": {lcm, func(tb *focustest.TB, v focus.Value) bool {
			return focus.AssertLedgerCloseTime(tb, v, 1_600_000_000, 1_800_000_000)
		}},
		"AssertClaimableBalanceID": {result, func(tb *focustest.TB, v focus.Value) bool {
			return focus.AssertClaimableBalanceID(tb, v, hash.HexString())
		}},
		"AssertAccountFlags": {setOptions, func(tb *focustest.TB, v focus.Value) bool {
			return focus.AssertAccountFlags(tb, v, xdr.AccountFlagsAuthRequiredFlag, 0)
		}},
	}
	for name, c := range checks {
		for form, v := range forms(t, c.value) {
			tb := focustest.New()
			if !c.call(tb, v) {
				t.Errorf("%s with %s input failed:\n%s", name, form, tb.Output())
			}
		}
	}

	// The SDK value and its pointer keep working.
	tb := focustest.New()
	if !focus.AssertLiquidityPoolWithdraw(tb, &withdraw, &pool, 70, 100, 200) ||
		!focus.AssertLedgerCloseMetaProtocol(tb, &lcm, 23) {
		t.Errorf("pointer inputs failed:\n%s", tb.Output())
	}

	// The clawback meta is already base64; the balance id may be base64 too.
	tb = focustest.New()
	if !focus.AssertClawbackClaimableBalanceMeta(tb, clawbackMeta, balanceID) ||
		!focus.AssertClawbackClaimableBalanceMeta(tb, clawbackMeta, mustMarshal(t, balanceID)) {
		t.Errorf("AssertClawbackClaimableBalanceMeta with base64 input failed:\n%s", tb.Output())
	}

	// A value of the wrong type is a failure naming the argument.
	tb = focustest.New()
	if focus.AssertContractWasmHash(tb, mustMarshal(t, lcm), sha256.Sum256(wasm)) ||
		!strings.Contains(tb.Output(), "AssertContractWasmHash: operation value could not be read") {
		t.Errorf("a non-operation was not reported:\n%s", tb.Output())
	}
	tb = focustest.New()
	if focus.AssertLedgerCloseTime(tb, 42, 0, 1) ||
		!strings.Contains(tb.Output(), "ledger close meta value could not be read") {
		t.Errorf("an unsupported value was not reported:\n%s", tb.Output())
	}
}

func TestAssertNoFootprintConflictsAcceptsValues(t *testing.T) {
	t.Parallel()

	envelope := func(readWrite ...xdr.LedgerKey) xdr.TransactionEnvelope {
		return xdr.TransactionEnvelope{
			Type: xdr.EnvelopeTypeEnvelopeTypeTx,
			V1: &xdr.TransactionV1Envelope{Tx: xdr.Transaction{SourceAccount: mustMuxed(t, testSource), Ext: xdr.TransactionExt{
				V: 1,
				SorobanData: &xdr.SorobanTransactionData{Resources: xdr.SorobanResources{
					Footprint: xdr.LedgerFootprint{ReadWrite: readWrite},
				}},
			}}},
		}
	}
	key := func(b byte) xdr.LedgerKey {
		return xdr.LedgerKey{Type: xdr.LedgerEntryTypeContractCode,
			ContractCode: &xdr.LedgerKeyContractCode{Hash: xdr.Hash{b}}}
	}
	a, b, clash := envelope(key(1)), envelope(key(2)), envelope(key(1))

	tb := focustest.New()
	if !focus.AssertNoFootprintConflicts(tb, []string{mustMarshal(t, a), mustMarshal(t, b)}) ||
		!focus.AssertNoFootprintConflicts(tb, []focus.Value{a, mustMarshal(t, b)}) ||
		!focus.AssertNoFootprintConflicts(tb, []*xdr.TransactionEnvelope{&a, &b}) {
		t.Errorf("value forms were rejected:\n%s", tb.Output())
	}

	tb = focustest.New()
	if focus.AssertNoFootprintConflicts(tb, []string{mustMarshal(t, a), mustMarshal(t, clash)}) ||
		!strings.Contains(tb.Output(), "WriteWrite conflict") {
		t.Errorf("a conflict between base64 envelopes was not found:\n%s", tb.Output())
	}

	for name, bad := range map[string]focus.Value{
		"nil":        nil,
		"not a list": "AAAA",
		"bytes":      []byte{1, 2},
		"bad member": []string{"not xdr"},
	} {
		tb := focustest.New()
		if focus.AssertNoFootprintConflicts(tb, bad) ||
			!strings.Contains(tb.Output(), "transactions could not be read") {
			t.Errorf("%s: was not reported:\n%s", name, tb.Output())
		}
	}
}
