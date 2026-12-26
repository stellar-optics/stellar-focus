package focus_test

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

func TestOperation(t *testing.T) {
	t.Parallel()

	tb := focustest.New()
	envelope := buildEnvelope(t, paymentOp(t, 1), paymentOp(t, 2))
	op := focus.Operation(tb, envelope, 1)
	if tb.Failed() {
		t.Fatalf("Operation reported a failure:\n%s", tb.Output())
	}
	if op.Body.PaymentOp == nil || op.Body.PaymentOp.Amount != 2 {
		t.Errorf("Operation(1) = %+v, want the payment of 2", op.Body)
	}

	focus.Operation(tb, envelope, 2)
	if !strings.Contains(tb.Output(), "Operation: ") {
		t.Errorf("a missing operation was not reported:\n%s", tb.Output())
	}
}

func TestScVal(t *testing.T) {
	t.Parallel()

	symbol := xdr.ScSymbol("transfer")
	symbolVal := xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &symbol}
	encoded, err := xdr.MarshalBase64(symbolVal)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		in       focus.Value
		want     string
		wantType xdr.ScValType
	}{
		"symbol":  {"transfer", "transfer", xdr.ScValTypeScvSymbol},
		"address": {testSource, testSource, xdr.ScValTypeScvAddress},
		"integer": {uint32(7), "7", xdr.ScValTypeScvU32},
		"base64":  {encoded, "transfer", xdr.ScValTypeScvSymbol},
	} {
		tb := focustest.New()
		got := focus.ScVal(tb, tc.in)
		if tb.Failed() || got.Type != tc.wantType || got.String() != tc.want {
			t.Errorf("%s: ScVal = %s %s, want %s %s\n%s", name, got.Type, got.String(), tc.wantType, tc.want, tb.Output())
		}
	}

	tb := focustest.New()
	if got := focus.ScVal(tb, struct{}{}); got.Type != xdr.ScValTypeScvVoid {
		t.Errorf("an unreadable value gave a %s, want a void", got.Type)
	}
	if !strings.Contains(tb.Output(), "ScVal: ") {
		t.Errorf("an unreadable value was not reported:\n%s", tb.Output())
	}
}

// TestBalanceChangesAgreesWithTheAssertion ties the two together: every change
// reported is one AssertBalanceChanged accepts.
func TestBalanceChangesAgreesWithTheAssertion(t *testing.T) {
	t.Parallel()

	thresholds := xdr.NewThreshold(1, 0, 0, 0)
	meta := metaV2(t, []xdr.LedgerEntryChange{
		stateChange(accountEntryValue(t, testSource, 100, thresholds)),
		updatedChange(accountEntryValue(t, testSource, 60, thresholds)),
		// Rewritten without moving, as a sequence bump does.
		stateChange(accountEntryValue(t, testDest, 5, thresholds)),
		updatedChange(accountEntryValue(t, testDest, 5, thresholds)),
	})

	tb := focustest.New()
	changes := focus.BalanceChanges(tb, meta)
	want := focus.BalanceChange{Account: testSource, Asset: "native", Delta: -40}
	if len(changes) != 1 || changes[0] != want {
		t.Fatalf("BalanceChanges = %+v, want only %+v", changes, want)
	}
	if !focus.AssertBalanceChanged(tb, meta, want.Account, want.Asset, want.Delta) {
		t.Errorf("the assertion disagrees:\n%s", tb.Output())
	}
}

// TestAssertReturnValueReadsV4 covers the meta version current networks emit.
func TestAssertReturnValueReadsV4(t *testing.T) {
	t.Parallel()

	tb := focustest.New()
	returned := focus.ScVal(tb, uint32(7))
	meta := errorReturnMetaV4(t, returned)
	if !focus.AssertReturnValue(tb, meta, returned) {
		t.Errorf("the return value of a V4 meta was not read:\n%s", tb.Output())
	}
	if focus.AssertReturnValue(tb, meta, focus.ScVal(tb, uint32(8))) {
		t.Error("the assertion passed for a different return value")
	}
	if !strings.Contains(tb.Output(), "contract returned u32(7), want u32(8)") {
		t.Errorf("the failure does not show both values:\n%s", tb.Output())
	}
}

func TestAssertFootprint(t *testing.T) {
	t.Parallel()

	key := func(hash byte) (xdr.LedgerKey, string) {
		k := xdr.LedgerKey{
			Type:         xdr.LedgerEntryTypeContractCode,
			ContractCode: &xdr.LedgerKeyContractCode{Hash: xdr.Hash{hash}},
		}
		encoded, err := focus.FootprintKey(k)
		if err != nil {
			t.Fatalf("FootprintKey: %v", err)
		}
		return k, encoded
	}
	roKey, ro := key(1)
	rwKey, rw := key(2)
	_, absent := key(3)

	env := sorobanEnvelope(t, 1, 1, 1, 1)
	env.V1.Tx.Ext.SorobanData.Resources.Footprint = xdr.LedgerFootprint{
		ReadOnly: []xdr.LedgerKey{roKey}, ReadWrite: []xdr.LedgerKey{rwKey},
	}

	tb := focustest.New()
	if !focus.AssertFootprintExact(tb, env, []string{ro}, []string{rw}) ||
		!focus.AssertFootprintContains(tb, env, []string{ro}, nil) {
		t.Fatalf("the transaction's own footprint was rejected:\n%s", tb.Output())
	}

	for name, tc := range map[string]struct {
		readOnly, readWrite []string
		parts               []string
	}{
		"missing":   {[]string{ro, absent}, []string{rw}, []string{"missing read-only key " + absent}},
		"extra":     {nil, []string{rw}, []string{"unexpected read-only key " + ro}},
		"wrong set": {[]string{rw}, []string{ro}, []string{"missing read-only key " + rw, "unexpected read-write key " + rw}},
	} {
		tb := focustest.New()
		if focus.AssertFootprintExact(tb, env, tc.readOnly, tc.readWrite) {
			t.Errorf("%s: the assertion passed, want a failure", name)
		}
		for _, part := range tc.parts {
			if !strings.Contains(tb.Output(), part) {
				t.Errorf("%s: message does not contain %q:\n%s", name, part, tb.Output())
			}
		}
	}
	if focus.AssertFootprintContains(tb, env, []string{absent}, nil) {
		t.Error("AssertFootprintContains passed for a key that is not there")
	}
}
