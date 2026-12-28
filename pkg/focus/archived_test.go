package focus_test

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// archivedEnvelope builds a Soroban envelope whose footprint holds the given
// read-only and read-write keys, and whose resource extension declares the
// given archived indices.
func archivedEnvelope(
	t *testing.T, readOnly, readWrite []xdr.LedgerKey, indices ...uint32,
) xdr.TransactionEnvelope {
	t.Helper()

	env := sorobanEnvelope(t, 100, 10, 10, 0)
	env.V1.Tx.Ext.SorobanData.Resources.Footprint = xdr.LedgerFootprint{
		ReadOnly:  readOnly,
		ReadWrite: readWrite,
	}

	archived := make([]xdr.Uint32, 0, len(indices))
	for _, index := range indices {
		archived = append(archived, xdr.Uint32(index))
	}
	env.V1.Tx.Ext.SorobanData.Ext = xdr.SorobanTransactionDataExt{
		V:           1,
		ResourceExt: &xdr.SorobanResourcesExtV0{ArchivedSorobanEntries: archived},
	}
	return env
}

// footprintKeys builds two account keys for use as a footprint.
func footprintKeys(t *testing.T) (first, second, readOnly xdr.LedgerKey) {
	t.Helper()

	thresholds := xdr.NewThreshold(1, 0, 0, 0)
	first = ledgerKeyOf(t, accountEntryValue(t, testSource, 1000, thresholds))
	second = ledgerKeyOf(t, accountEntryValue(t, testDest, 1000, thresholds))
	readOnly = ledgerKeyOf(t, accountEntryValue(t, testIssuer, 1000, thresholds))
	return first, second, readOnly
}

func TestAssertArchivedEntries(t *testing.T) {
	t.Parallel()

	first, second, _ := footprintKeys(t)
	env := archivedEnvelope(t, nil, []xdr.LedgerKey{first, second}, 0, 1)

	// A set comparison ignores order and duplicates.
	tb := focustest.New()
	if !focus.AssertArchivedEntries(tb, env, second, first, first) {
		t.Fatalf("set comparison failed:\n%s", tb.Output())
	}

	// A key may be given as base64 XDR.
	encoded, err := xdr.MarshalBase64(first)
	if err != nil {
		t.Fatalf("encoding the key: %v", err)
	}
	tb = focustest.New()
	if !focus.AssertArchivedEntries(tb, env, encoded, second) {
		t.Fatalf("base64 key did not match:\n%s", tb.Output())
	}
}

func TestAssertArchivedEntriesFailure(t *testing.T) {
	t.Parallel()

	first, second, readOnly := footprintKeys(t)
	env := archivedEnvelope(t, nil, []xdr.LedgerKey{first, second}, 0)

	tb := focustest.New()
	if focus.AssertArchivedEntries(tb, env, readOnly) {
		t.Fatal("expected a key that is not archived to fail")
	}
	out := tb.Output()
	if !strings.Contains(out, "archived entries differ") {
		t.Errorf("failure does not describe the difference:\n%s", out)
	}
	if !strings.Contains(out, "missing (1)") || !strings.Contains(out, "unexpected (1)") {
		t.Errorf("failure does not list both sides:\n%s", out)
	}
}

func TestAssertArchivedEntriesRejectsMalformedIndices(t *testing.T) {
	t.Parallel()

	first, second, readOnly := footprintKeys(t)

	tests := []struct {
		name    string
		env     xdr.TransactionEnvelope
		message string
	}{
		{
			name:    "out of range",
			env:     archivedEnvelope(t, []xdr.LedgerKey{readOnly}, []xdr.LedgerKey{first, second}, 5),
			message: "out of range",
		},
		{
			name:    "read-only reference",
			env:     archivedEnvelope(t, []xdr.LedgerKey{readOnly}, []xdr.LedgerKey{first, second}, 2),
			message: "read-only footprint key",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			if focus.AssertArchivedEntries(tb, tc.env, first) {
				t.Fatal("expected a malformed index to fail")
			}
			if !strings.Contains(tb.Output(), tc.message) {
				t.Errorf("failure does not say %q:\n%s", tc.message, tb.Output())
			}
			if !strings.Contains(tb.Output(), "malformed") {
				t.Errorf("failure does not call the indices malformed:\n%s", tb.Output())
			}

			tb = focustest.New()
			if focus.AssertNoArchivedEntries(tb, tc.env) {
				t.Fatal("expected AssertNoArchivedEntries to reject a malformed index")
			}
			if !strings.Contains(tb.Output(), tc.message) {
				t.Errorf("failure does not say %q:\n%s", tc.message, tb.Output())
			}
		})
	}
}

func TestAssertNoArchivedEntries(t *testing.T) {
	t.Parallel()

	first, _, _ := footprintKeys(t)

	tb := focustest.New()
	if !focus.AssertNoArchivedEntries(tb, archivedEnvelope(t, nil, []xdr.LedgerKey{first})) {
		t.Fatalf("an envelope with no indices should pass:\n%s", tb.Output())
	}

	env := archivedEnvelope(t, nil, []xdr.LedgerKey{first}, 0)
	tb = focustest.New()
	if focus.AssertNoArchivedEntries(tb, env) {
		t.Fatal("expected an archived entry to fail")
	}
	if !strings.Contains(tb.Output(), "want none") {
		t.Errorf("failure does not say none were wanted:\n%s", tb.Output())
	}
}

func TestAssertNoArchivedEntriesOnPlainEnvelope(t *testing.T) {
	t.Parallel()

	tb := focustest.New()
	if !focus.AssertNoArchivedEntries(tb, buildEnvelope(t, paymentOp(t, 100))) {
		t.Fatalf("a transaction without Soroban data declares no archived entries:\n%s", tb.Output())
	}
}

func TestAssertArchivedEntriesOnPlainEnvelope(t *testing.T) {
	t.Parallel()

	first, _, _ := footprintKeys(t)
	tb := focustest.New()
	if focus.AssertArchivedEntries(tb, buildEnvelope(t, paymentOp(t, 100)), first) {
		t.Fatal("expected an envelope without Soroban data to fail")
	}
	if !strings.Contains(tb.Output(), "no Soroban data") {
		t.Errorf("failure does not explain the missing data:\n%s", tb.Output())
	}
}

func TestAssertArchivedEntriesThroughFeeBump(t *testing.T) {
	t.Parallel()

	first, second, _ := footprintKeys(t)
	inner := archivedEnvelope(t, nil, []xdr.LedgerKey{first, second}, 1)
	feeBump := feeBumpEnvelopeValue(t, inner, nil, nil)

	tb := focustest.New()
	if !focus.AssertArchivedEntries(tb, feeBump, second) {
		t.Fatalf("the inner transaction's archived entry was not read:\n%s", tb.Output())
	}

	tb = focustest.New()
	if focus.AssertNoArchivedEntries(tb, feeBump) {
		t.Fatal("expected the fee bump's inner archived entry to be reported")
	}
}

func TestPrettyIncludesArchivedIndices(t *testing.T) {
	t.Parallel()

	first, second, _ := footprintKeys(t)
	env := archivedEnvelope(t, nil, []xdr.LedgerKey{first, second}, 0, 1)

	for _, out := range []string{focus.Pretty(env), focus.PrettyAs("TransactionEnvelope", env)} {
		if !strings.Contains(out, "archivedSorobanEntries: [0 1]") {
			t.Errorf("Pretty output does not include the archived indices:\n%s", out)
		}
	}

	// An envelope with no archived indices does not grow the output.
	out := focus.Pretty(archivedEnvelope(t, nil, []xdr.LedgerKey{first}))
	if strings.Contains(out, "archivedSorobanEntries") {
		t.Errorf("Pretty output mentions archived indices when there are none:\n%s", out)
	}
}
