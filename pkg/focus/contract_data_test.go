package focus_test

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focus/require"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// Ledger entry change builders, in the shape the protocol records them: an
// update or removal is a state image followed by the write.

func created(e xdr.LedgerEntry) xdr.LedgerEntryChange {
	return xdr.LedgerEntryChange{Type: xdr.LedgerEntryChangeTypeLedgerEntryCreated, Created: &e}
}

func stateOf(e xdr.LedgerEntry) xdr.LedgerEntryChange {
	return xdr.LedgerEntryChange{Type: xdr.LedgerEntryChangeTypeLedgerEntryState, State: &e}
}

func updated(e xdr.LedgerEntry) xdr.LedgerEntryChange {
	return xdr.LedgerEntryChange{Type: xdr.LedgerEntryChangeTypeLedgerEntryUpdated, Updated: &e}
}

func removed(t *testing.T, e xdr.LedgerEntry) xdr.LedgerEntryChange {
	t.Helper()
	key, err := e.LedgerKey()
	if err != nil {
		t.Fatalf("ledger key: %v", err)
	}
	return xdr.LedgerEntryChange{Type: xdr.LedgerEntryChangeTypeLedgerEntryRemoved, Removed: &key}
}

// metaBuilders runs a test against both meta versions Soroban produces.
var metaBuilders = map[string]func(*testing.T, ...xdr.LedgerEntryChange) string{
	"v3": func(t *testing.T, changes ...xdr.LedgerEntryChange) string {
		t.Helper()
		return metaV3WithTx(t, changes)
	},
	"v4": func(t *testing.T, changes ...xdr.LedgerEntryChange) string {
		t.Helper()
		return metaV4WithChanges(t, changes)
	},
}

func persistent(t *testing.T, contract string, key, value xdr.ScVal) xdr.LedgerEntry {
	t.Helper()
	return contractDataEntry(t, contract, key, value, xdr.ContractDataDurabilityPersistent)
}

func balanceKey(t *testing.T, owner string) xdr.ScVal {
	t.Helper()
	vec := xdr.ScVec{scSymbol("Balance"), scAddress(t, owner)}
	pv := &vec
	return xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: &pv}
}

func TestAssertContractDataChangedPasses(t *testing.T) {
	t.Parallel()

	contract := constructorContractID(t, 1)
	alice := testSource
	key := balanceKey(t, alice)
	b100 := persistent(t, contract, key, scI128Val(100))
	b40 := persistent(t, contract, key, scI128Val(40))
	counter := persistent(t, contract, scSymbol("counter"), scU32(1))
	nonce := contractDataEntry(t, contract, scSymbol("nonce"), scU64(7), xdr.ContractDataDurabilityTemporary)

	for version, build := range metaBuilders {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			meta := build(t,
				stateOf(b100), updated(b40),
				created(counter),
				created(nonce),
			)
			removal := build(t, stateOf(b40), removed(t, b40))

			cases := []struct {
				name          string
				meta          string
				key           any
				before, after any
				opts          []focus.Option
			}{
				{"an update, with Go integers for i128 values", meta, []any{"Balance", alice}, 100, 40, nil},
				{"an update, with ScVals", meta, key, scI128Val(100), scI128Val(40), nil},
				{"a created key", meta, "counter", nil, uint32(1), nil},
				{"a removed key", removal, []any{"Balance", alice}, 40, nil, nil},
				{"temporary storage", meta, "nonce", nil, uint64(7),
					[]focus.Option{focus.WithDurability(xdr.ContractDataDurabilityTemporary)}},
			}
			for _, tc := range cases {
				tb := focustest.New()
				if !focus.AssertContractDataChanged(tb, tc.meta, contract, tc.key, tc.before, tc.after, tc.opts...) {
					t.Errorf("%s: failed:\n%s", tc.name, tb.Output())
				}
			}
		})
	}
}

func TestAssertContractDataChangedFailures(t *testing.T) {
	t.Parallel()

	contract := constructorContractID(t, 1)
	key := balanceKey(t, testSource)
	b100 := persistent(t, contract, key, scI128Val(100))
	b50 := persistent(t, contract, key, scI128Val(50))
	counter := persistent(t, contract, scSymbol("counter"), scU32(1))
	meta := metaV4WithChanges(t, []xdr.LedgerEntryChange{stateOf(b100), updated(b50), created(counter)})

	cases := []struct {
		name          string
		key           any
		before, after any
		opts          []focus.Option
		want          []string
	}{
		{
			name: "wrong after value",
			key:  key, before: 100, after: 40,
			want: []string{
				`persistent key vec["Balance", GCJNH…ZST6] of contract`,
				"after: want i128(40), got i128(50)",
				"actual:   i128(100) → i128(50)",
				`other storage of contract`, `persistent "counter": (absent: created) → u32(1)`,
			},
		},
		{
			name: "created, but the key existed",
			key:  key, before: nil, after: 50,
			want: []string{"before: want the key absent (created by this transaction), got i128(100)"},
		},
		{
			name: "removed, but the key is still there",
			key:  key, before: 100, after: nil,
			want: []string{"after: want the key absent (removed by this transaction), got i128(50)"},
		},
		{
			name: "a key the transaction did not change",
			key:  "missing", before: 1, after: 2,
			want: []string{`did not change persistent key "missing"`, `persistent "counter"`, `persistent vec["Balance"`},
		},
		{
			name: "the right key in the wrong storage",
			key:  "counter", before: nil, after: uint32(1),
			opts: []focus.Option{focus.WithDurability(xdr.ContractDataDurabilityTemporary)},
			want: []string{`did not change temporary key "counter"`, `persistent "counter"`},
		},
		{
			name: "both nil",
			key:  "counter",
			want: []string{"before and after are both nil"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tb := focustest.New()
			if focus.AssertContractDataChanged(tb, meta, contract, tc.key, tc.before, tc.after, tc.opts...) {
				t.Fatal("passed")
			}
			for _, w := range tc.want {
				if !strings.Contains(tb.Output(), w) {
					t.Errorf("output lacks %q:\n%s", w, tb.Output())
				}
			}
		})
	}

	tb := focustest.New()
	if focus.AssertContractDataChanged(tb, meta, "GABC", "counter", nil, 1) ||
		!strings.Contains(tb.Output(), "not a valid strkey contract address") {
		t.Errorf("a bad contract address was not reported:\n%s", tb.Output())
	}
}

// positionSpec declares a struct the way a contract's interface does.
func positionSpec() []xdr.ScSpecEntry {
	field := func(name string, typ xdr.ScSpecType) xdr.ScSpecUdtStructFieldV0 {
		return xdr.ScSpecUdtStructFieldV0{Name: name, Type: xdr.ScSpecTypeDef{Type: typ}}
	}
	return []xdr.ScSpecEntry{{
		Kind: xdr.ScSpecEntryKindScSpecEntryUdtStructV0,
		UdtStructV0: &xdr.ScSpecUdtStructV0{
			Name: "Position",
			Fields: []xdr.ScSpecUdtStructFieldV0{
				field("amount", xdr.ScSpecTypeScSpecTypeI128),
				field("owner", xdr.ScSpecTypeScSpecTypeAddress),
			},
		},
	}}
}

func position(t *testing.T, amount int64, owner string) xdr.ScVal {
	t.Helper()
	m := xdr.ScMap{
		{Key: scSymbol("amount"), Val: scI128Val(amount)},
		{Key: scSymbol("owner"), Val: scAddress(t, owner)},
	}
	pm := &m
	return xdr.ScVal{Type: xdr.ScValTypeScvMap, Map: &pm}
}

func TestAssertContractDataChangedNamesStructFields(t *testing.T) {
	t.Parallel()

	contract := constructorContractID(t, 3)
	before := persistent(t, contract, scSymbol("pos"), position(t, 10, testSource))
	after := persistent(t, contract, scSymbol("pos"), position(t, 25, testSource))
	meta := metaV3WithTx(t, []xdr.LedgerEntryChange{stateOf(before), updated(after)})

	want := func(amount int) map[string]any {
		return map[string]any{"amount": amount, "owner": testSource}
	}

	tb := focustest.New()
	if !focus.AssertContractDataChanged(tb, meta, contract, "pos", want(10), want(25),
		focus.WithSpec(positionSpec())) {
		t.Fatalf("the spec-aware comparison failed:\n%s", tb.Output())
	}

	tb = focustest.New()
	focus.AssertContractDataChanged(tb, meta, contract, "pos", want(10), want(30), focus.WithSpec(positionSpec()))
	for _, w := range []string{
		"after: want {amount: i128(30), owner: GCJNH…ZST6}, got {amount: i128(25), owner: GCJNH…ZST6}",
		"amount: want i128(30), got i128(25)",
		"actual:   {amount: i128(10), owner: GCJNH…ZST6} → {amount: i128(25)",
	} {
		if !strings.Contains(tb.Output(), w) {
			t.Errorf("spec-aware failure lacks %q:\n%s", w, tb.Output())
		}
	}
	if strings.Contains(tb.Output(), "owner: want") {
		t.Errorf("a matching field was reported as different:\n%s", tb.Output())
	}

	// Without a spec the struct's fields are still named, from its symbols.
	tb = focustest.New()
	focus.AssertContractDataChanged(tb, meta, contract, "pos", want(10), want(30))
	if !strings.Contains(tb.Output(), "amount: want i128(30), got i128(25)") ||
		!strings.Contains(tb.Output(), `want map{"amount": i128(30)`) {
		t.Errorf("the field-level diff without a spec is missing:\n%s", tb.Output())
	}
}

func TestAssertContractDataChangedInInstanceStorage(t *testing.T) {
	t.Parallel()

	contract := constructorContractID(t, 5)
	oldAdmin, newAdmin := testSource, testDest
	before := contractInstanceEntry(t, contract,
		xdr.ScMapEntry{Key: scSymbol("Admin"), Val: scAddress(t, oldAdmin)},
		xdr.ScMapEntry{Key: scSymbol("Fee"), Val: scU32(30)})
	after := contractInstanceEntry(t, contract,
		xdr.ScMapEntry{Key: scSymbol("Admin"), Val: scAddress(t, newAdmin)},
		xdr.ScMapEntry{Key: scSymbol("Fee"), Val: scU32(30)},
		xdr.ScMapEntry{Key: scSymbol("Paused"), Val: scBool(false)})

	for version, build := range metaBuilders {
		t.Run(version, func(t *testing.T) {
			t.Parallel()
			meta := build(t, stateOf(before), updated(after))

			tb := focustest.New()
			if !focus.AssertContractDataChanged(tb, meta, contract, "Admin", oldAdmin, newAdmin, focus.InInstanceStorage()) ||
				!focus.AssertContractDataChanged(tb, meta, contract, "Paused", nil, false, focus.InInstanceStorage()) {
				t.Fatalf("instance storage changes were not found:\n%s", tb.Output())
			}

			tb = focustest.New()
			if focus.AssertContractDataChanged(tb, meta, contract, "Fee", 30, 31, focus.InInstanceStorage()) {
				t.Fatal("an unchanged instance key passed")
			}
			for _, w := range []string{`did not change instance storage key "Fee"`, `instance   "Admin"`, `instance   "Paused"`} {
				if !strings.Contains(tb.Output(), w) {
					t.Errorf("output lacks %q:\n%s", w, tb.Output())
				}
			}
		})
	}
}

func TestRequireContractDataChanged(t *testing.T) {
	t.Parallel()
	contract := constructorContractID(t, 1)
	meta := metaV4WithChanges(t, []xdr.LedgerEntryChange{created(persistent(t, contract, scSymbol("k"), scU32(1)))})

	tb := focustest.New()
	require.ContractDataChanged(tb, meta, contract, "k", nil, uint32(2))
	if tb.FatalCount() == 0 || tb.ErrorCount() != 0 {
		t.Errorf("the require mirror did not stop the test:\n%s", tb.Output())
	}
}

// ExampleAssertContractDataChanged pins what one invocation did to a token
// balance: Alice's balance key went from 100 to 40. The key is the
// contract's DataKey::Balance(alice), written as the vector it encodes to.
func ExampleAssertContractDataChanged() {
	var t focus.TB  // the test's *testing.T
	var meta string // the invocation's TransactionMeta, base64

	const token = "CA3D5KRYM6CB7OWQ6TWYRR3Z4T7GNZLKERYNZGGA5SOAOPIFY6YQGAXE"
	const alice = "GCJNHFXJEQEY54NPKU4DBMT5WOBJUHMYSFBDAQF4OMTEGJN4BQU7ZST6"

	if t != nil {
		focus.AssertContractDataChanged(t, meta, token, []any{"Balance", alice}, 100, 40)
	}
}
