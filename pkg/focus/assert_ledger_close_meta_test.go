package focus_test

import (
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// ledgerMetaV1 builds a V1 LedgerCloseMeta with one transaction, for the
// ledger-level assertions.
func ledgerMetaV1(t *testing.T, hash xdr.Hash, txMeta xdr.TransactionMeta) xdr.LedgerCloseMeta {
	t.Helper()

	meta := buildLedgerCloseMeta(t, 1, 23, 1_700_000_000)
	meta.V1.TxSet = validGeneralizedTxSet()
	meta.V1.TxProcessing = []xdr.TransactionResultMeta{{
		Result:            xdr.TransactionResultPair{TransactionHash: hash, Result: successResult()},
		TxApplyProcessing: txMeta,
	}}
	return meta
}

// ledgerMetaV2 builds a V2 LedgerCloseMeta with one transaction.
func ledgerMetaV2(t *testing.T, hash xdr.Hash, txMeta xdr.TransactionMeta) xdr.LedgerCloseMeta {
	t.Helper()

	meta := buildLedgerCloseMeta(t, 2, 23, 1_700_000_000)
	meta.V2.TxSet = validGeneralizedTxSet()
	meta.V2.TxProcessing = []xdr.TransactionResultMetaV1{{
		Result:            xdr.TransactionResultPair{TransactionHash: hash, Result: successResult()},
		TxApplyProcessing: txMeta,
	}}
	return meta
}

// ledgerMetaV0 builds a V0 LedgerCloseMeta with one transaction.
func ledgerMetaV0(t *testing.T, hash xdr.Hash, txMeta xdr.TransactionMeta) xdr.LedgerCloseMeta {
	t.Helper()

	meta := buildLedgerCloseMeta(t, 0, 23, 1_700_000_000)
	meta.V0.TxProcessing = []xdr.TransactionResultMeta{{
		Result:            xdr.TransactionResultPair{TransactionHash: hash, Result: successResult()},
		TxApplyProcessing: txMeta,
	}}
	return meta
}

// validGeneralizedTxSet builds a transaction set that encodes, so a ledger
// carrying it can be marshalled for the Value-form tests.
func validGeneralizedTxSet() xdr.GeneralizedTransactionSet {
	return xdr.GeneralizedTransactionSet{
		V:       1,
		V1TxSet: &xdr.TransactionSetV1{Phases: []xdr.TransactionPhase{}},
	}
}

// successResult builds a successful transaction result that encodes.
func successResult() xdr.TransactionResult {
	results := []xdr.OperationResult{}
	return xdr.TransactionResult{
		FeeCharged: 100,
		Result: xdr.TransactionResultResult{
			Code:    xdr.TransactionResultCodeTxSuccess,
			Results: &results,
		},
	}
}

func hashHex(hash xdr.Hash) string {
	return hex.EncodeToString(hash[:])
}

func testTxHash(seed byte) xdr.Hash {
	var hash xdr.Hash
	for i := range hash {
		hash[i] = seed
	}
	return hash
}

func TestAssertEvictedKeys(t *testing.T) {
	t.Parallel()

	thresholds := xdr.NewThreshold(1, 0, 0, 0)
	first := accountEntryValue(t, testSource, 1000, thresholds)
	second := accountEntryValue(t, testDest, 1000, thresholds)
	firstKey := ledgerKeyOf(t, first)
	secondKey := ledgerKeyOf(t, second)

	meta := ledgerMetaV1(t, testTxHash(1), xdr.TransactionMeta{V: 2, V2: &xdr.TransactionMetaV2{}})
	meta.V1.EvictedKeys = []xdr.LedgerKey{firstKey, secondKey}

	// A set comparison ignores order and duplicates.
	tb := focustest.New()
	if !focus.AssertEvictedKeys(tb, meta, secondKey, firstKey, firstKey) {
		t.Fatalf("set comparison failed:\n%s", tb.Output())
	}

	// A key given as base64 XDR resolves to the same identity.
	encoded, err := xdr.MarshalBase64(firstKey)
	if err != nil {
		t.Fatalf("encoding the key: %v", err)
	}
	tb = focustest.New()
	if !focus.AssertEvictedKeys(tb, meta, encoded, secondKey) {
		t.Fatalf("base64 key did not match:\n%s", tb.Output())
	}

	// No keys asserts that nothing was evicted.
	tb = focustest.New()
	if focus.AssertEvictedKeys(tb, meta) {
		t.Fatal("expected an empty want to fail when keys were evicted")
	}
	if !strings.Contains(tb.Output(), "unexpected (2)") {
		t.Errorf("failure does not list the evicted keys:\n%s", tb.Output())
	}

	tb = focustest.New()
	if focus.AssertEvictedKeys(tb, meta, firstKey) {
		t.Fatal("expected a subset to fail")
	}
	if !strings.Contains(tb.Output(), "unexpected (1)") {
		t.Errorf("failure does not list the unexpected key:\n%s", tb.Output())
	}
}

func TestAssertEvictedKeysRejectsV0(t *testing.T) {
	t.Parallel()

	meta := buildLedgerCloseMeta(t, 0, 23, 1_700_000_000)
	tb := focustest.New()
	if focus.AssertEvictedKeys(tb, meta) {
		t.Fatal("expected a V0 ledger to fail")
	}
	if !strings.Contains(tb.Output(), "does not record evicted keys") {
		t.Errorf("failure does not explain the missing field:\n%s", tb.Output())
	}
}

func TestAssertKeyEvicted(t *testing.T) {
	t.Parallel()

	key := ledgerKeyOf(t, accountEntryValue(t, testSource, 1000, xdr.NewThreshold(1, 0, 0, 0)))
	meta := ledgerMetaV1(t, testTxHash(1), xdr.TransactionMeta{V: 2, V2: &xdr.TransactionMetaV2{}})
	meta.V1.EvictedKeys = []xdr.LedgerKey{key}

	tb := focustest.New()
	if !focus.AssertKeyEvicted(tb, meta, key) {
		t.Fatalf("expected the key to be reported as evicted:\n%s", tb.Output())
	}

	other := ledgerKeyOf(t, accountEntryValue(t, testDest, 1000, xdr.NewThreshold(1, 0, 0, 0)))
	tb = focustest.New()
	if focus.AssertKeyEvicted(tb, meta, other) {
		t.Fatal("expected a key that was not evicted to fail")
	}
	if !strings.Contains(tb.Output(), "was not evicted") {
		t.Errorf("failure does not say the key was not evicted:\n%s", tb.Output())
	}
}

func TestAssertLiveSorobanStateSize(t *testing.T) {
	t.Parallel()

	meta := ledgerMetaV1(t, testTxHash(1), xdr.TransactionMeta{V: 2, V2: &xdr.TransactionMetaV2{}})
	meta.V1.TotalByteSizeOfLiveSorobanState = xdr.Uint64(4096)

	tb := focustest.New()
	if !focus.AssertLiveSorobanStateSize(tb, meta, 4000, 4100) {
		t.Fatalf("expected the size to be within bounds:\n%s", tb.Output())
	}

	tb = focustest.New()
	if !focus.AssertLiveSorobanStateSize(tb, meta, 4096, 4096) {
		t.Fatalf("expected an exact bound to pass:\n%s", tb.Output())
	}

	tb = focustest.New()
	if focus.AssertLiveSorobanStateSize(tb, meta, 0, 1000) {
		t.Fatal("expected an out-of-range size to fail")
	}
	if !strings.Contains(tb.Output(), "4096 byte(s)") {
		t.Errorf("failure does not name the actual size:\n%s", tb.Output())
	}

	tb = focustest.New()
	if focus.AssertLiveSorobanStateSize(tb, meta, 10, 5) {
		t.Fatal("expected reversed bounds to fail")
	}
	if !strings.Contains(tb.Output(), "bounds are reversed") {
		t.Errorf("failure does not explain the reversed bounds:\n%s", tb.Output())
	}
}

func TestAssertLiveSorobanStateSizeRejectsV0(t *testing.T) {
	t.Parallel()

	meta := buildLedgerCloseMeta(t, 0, 23, 1_700_000_000)
	tb := focustest.New()
	if focus.AssertLiveSorobanStateSize(tb, meta, 0, 100) {
		t.Fatal("expected a V0 ledger to fail")
	}
	if !strings.Contains(tb.Output(), "does not record the live Soroban state size") {
		t.Errorf("failure does not explain the missing field:\n%s", tb.Output())
	}
}

func TestAssertTransactionInLedgerAndMetaLookup(t *testing.T) {
	t.Parallel()

	hash := testTxHash(7)
	txMeta := xdr.TransactionMeta{V: 2, V2: &xdr.TransactionMetaV2{}}

	for _, tc := range []struct {
		name string
		meta xdr.LedgerCloseMeta
	}{
		{"V0", ledgerMetaV0(t, hash, txMeta)},
		{"V1", ledgerMetaV1(t, hash, txMeta)},
		{"V2", ledgerMetaV2(t, hash, txMeta)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			// A hash may be a hex string, an xdr.Hash or raw bytes.
			tb := focustest.New()
			if !focus.AssertTransactionInLedger(tb, tc.meta, hashHex(hash)) {
				t.Fatalf("hex hash did not match:\n%s", tb.Output())
			}
			tb = focustest.New()
			if !focus.AssertTransactionInLedger(tb, tc.meta, hash) {
				t.Fatalf("xdr hash did not match:\n%s", tb.Output())
			}
			tb = focustest.New()
			if !focus.AssertTransactionInLedger(tb, tc.meta, hash[:]) {
				t.Fatalf("raw hash bytes did not match:\n%s", tb.Output())
			}

			got, err := focus.TransactionMetaFromLedger(tc.meta, hash)
			if err != nil {
				t.Fatalf("TransactionMetaFromLedger: %v", err)
			}
			want, err := xdr.MarshalBase64(&txMeta)
			if err != nil {
				t.Fatalf("encoding the wanted meta: %v", err)
			}
			if got != want {
				t.Errorf("meta = %v, want %v", got, want)
			}
		})
	}
}

func TestAssertTransactionInLedgerRejectsAMissingTransaction(t *testing.T) {
	t.Parallel()

	meta := ledgerMetaV1(t, testTxHash(1), xdr.TransactionMeta{V: 2, V2: &xdr.TransactionMetaV2{}})

	tb := focustest.New()
	if focus.AssertTransactionInLedger(tb, meta, testTxHash(2)) {
		t.Fatal("expected a missing transaction to fail")
	}
	if !strings.Contains(tb.Output(), "is not in ledger") {
		t.Errorf("failure does not say the transaction is missing:\n%s", tb.Output())
	}

	if _, err := focus.TransactionMetaFromLedger(meta, testTxHash(2)); err == nil {
		t.Fatal("expected a missing transaction to return an error")
	}
}

func TestAssertUpgradeApplied(t *testing.T) {
	t.Parallel()

	version := xdr.Uint32(23)
	meta := ledgerMetaV1(t, testTxHash(1), xdr.TransactionMeta{V: 2, V2: &xdr.TransactionMetaV2{}})
	meta.V1.UpgradesProcessing = []xdr.UpgradeEntryMeta{{
		Upgrade: xdr.LedgerUpgrade{
			Type:             xdr.LedgerUpgradeTypeLedgerUpgradeVersion,
			NewLedgerVersion: &version,
		},
	}}

	for _, want := range []focus.Value{
		"protocol",
		"version",
		xdr.LedgerUpgradeTypeLedgerUpgradeVersion,
		xdr.LedgerUpgrade{Type: xdr.LedgerUpgradeTypeLedgerUpgradeVersion},
	} {
		tb := focustest.New()
		if !focus.AssertUpgradeApplied(tb, meta, want) {
			t.Errorf("upgrade %v was not matched:\n%s", want, tb.Output())
		}
	}

	tb := focustest.New()
	if focus.AssertUpgradeApplied(tb, meta, "base_fee") {
		t.Fatal("expected a missing upgrade to fail")
	}
	if !strings.Contains(tb.Output(), "protocol → 23") {
		t.Errorf("failure does not list the upgrade that was applied:\n%s", tb.Output())
	}

	tb = focustest.New()
	if focus.AssertUpgradeApplied(tb, meta, "not-a-real-upgrade") {
		t.Fatal("expected an unknown upgrade name to fail")
	}
	if !strings.Contains(tb.Output(), "is not a ledger upgrade type") {
		t.Errorf("failure does not explain the unknown name:\n%s", tb.Output())
	}
}

func TestLedgerCloseMetaAssertionsAcceptEveryValueForm(t *testing.T) {
	t.Parallel()

	meta := ledgerMetaV1(t, testTxHash(1), xdr.TransactionMeta{V: 2, V2: &xdr.TransactionMetaV2{}})
	meta.V1.TotalByteSizeOfLiveSorobanState = xdr.Uint64(10)

	encoded, decoded, err := focus.Encode(meta, "LedgerCloseMeta")
	if err != nil {
		t.Fatalf("encoding the ledger: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("decoding base64: %v", err)
	}

	for _, value := range []focus.Value{encoded, raw, meta, &meta, decoded} {
		tb := focustest.New()
		if !focus.AssertLiveSorobanStateSize(tb, value, 10, 10) {
			t.Errorf("%T was not accepted:\n%s", value, tb.Output())
		}
	}
}

func TestAssertUpgradeAppliedOnV0(t *testing.T) {
	t.Parallel()

	version := xdr.Uint32(23)
	meta := ledgerMetaV0(t, testTxHash(1), xdr.TransactionMeta{V: 2, V2: &xdr.TransactionMetaV2{}})
	meta.V0.UpgradesProcessing = []xdr.UpgradeEntryMeta{{
		Upgrade: xdr.LedgerUpgrade{
			Type:             xdr.LedgerUpgradeTypeLedgerUpgradeVersion,
			NewLedgerVersion: &version,
		},
	}}

	tb := focustest.New()
	if !focus.AssertUpgradeApplied(tb, meta, "protocol") {
		t.Fatalf("a V0 ledger's upgrades were not read:\n%s", tb.Output())
	}
}
