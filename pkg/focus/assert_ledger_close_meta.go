package focus

import (
	"fmt"
	"sort"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// Ledger close meta assertions read the fields a LedgerCloseMeta records
// about a whole ledger rather than about one transaction. They are the
// assertions to reach for when the property under test is the ledger's own
// behaviour: which keys the protocol evicted, how large the live Soroban state
// grew, whether a protocol upgrade was applied.
//
// Every one accepts the LedgerCloseMeta as a Value — base64 XDR, raw bytes, an
// xdr.LedgerCloseMeta or a decoded *lens.Value — so a captured fixture can be
// passed straight from golden.Load without a conversion at the call site.

// resolveLedgerKeySet resolves a list of key arguments into a set of
// canonical identities, reporting which argument failed.
func resolveLedgerKeySet(t TB, assertion, label string, values []Value) (map[string]string, bool) {
	t.Helper()

	out := make(map[string]string, len(values))
	for i, v := range values {
		key, ok := resolveLedgerKey(t, fmt.Sprintf("%s: %s[%d]", assertion, label, i), v)
		if !ok {
			return nil, false
		}
		out[key.keyID] = key.label
	}
	return out, true
}

// describeKeySet renders a set of keys for a failure message.
func describeKeySet(keys map[string]string) string {
	if len(keys) == 0 {
		return "(none)"
	}
	labels := make([]string, 0, len(keys))
	for _, label := range keys {
		labels = append(labels, label)
	}
	sort.Strings(labels)

	var b strings.Builder
	for i, label := range labels {
		fmt.Fprintf(&b, "  [%d] %s", i, label)
		if i < len(labels)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// describeKeySetDiff renders what a set comparison found.
func describeKeySetDiff(want, got map[string]string) string {
	var missing, unexpected []string
	for id, label := range want {
		if _, ok := got[id]; !ok {
			missing = append(missing, label)
		}
	}
	for id, label := range got {
		if _, ok := want[id]; !ok {
			unexpected = append(unexpected, label)
		}
	}
	sort.Strings(missing)
	sort.Strings(unexpected)

	var b strings.Builder
	if len(missing) > 0 {
		fmt.Fprintf(&b, "missing (%d):\n", len(missing))
		for _, label := range missing {
			fmt.Fprintf(&b, "  - %s\n", label)
		}
	}
	if len(unexpected) > 0 {
		fmt.Fprintf(&b, "unexpected (%d):\n", len(unexpected))
		for _, label := range unexpected {
			fmt.Fprintf(&b, "  + %s\n", label)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// AssertEvictedKeys checks that the ledger evicted exactly the given keys.
//
// The keys are compared as a set: order and duplicates do not matter. Passing
// no keys asserts that the ledger evicted nothing.
//
// It accepts any LedgerCloseMeta — V0, V1 or V2 — but V0 does not record
// evicted keys, so the assertion reports that the field is unavailable rather
// than passing on an empty list.
func AssertEvictedKeys(t TB, lcm Value, want ...Value) bool {
	t.Helper()
	const assertion = "AssertEvictedKeys"

	meta, ok := ledgerCloseMetaFrom(t, assertion, lcm)
	if !ok {
		return false
	}
	raw, available := ledgerEvictedKeys(meta)
	if !available {
		t.Errorf("%s: a LedgerCloseMeta V%d does not record evicted keys; eviction was introduced "+
			"with LedgerCloseMeta V1", assertion, meta.V)
		return false
	}

	wantSet, ok := resolveLedgerKeySet(t, assertion, "want", want)
	if !ok {
		return false
	}

	gotSet := make(map[string]string, len(raw))
	for _, key := range raw {
		id, err := ledgerKeyID(key)
		if err != nil {
			t.Errorf("%s: an evicted key could not be read: %v", assertion, err)
			return false
		}
		gotSet[id] = describeLedgerKey(key)
	}

	if len(wantSet) == len(gotSet) {
		same := true
		for id := range wantSet {
			if _, ok := gotSet[id]; !ok {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}

	t.Errorf("%s: evicted keys differ\n\n%s\n\nevicted keys present (%d):\n%s",
		assertion, describeKeySetDiff(wantSet, gotSet), len(gotSet), describeKeySet(gotSet))
	return false
}

// AssertKeyEvicted checks that the ledger evicted key.
//
// It accepts the same key forms as the ledger entry assertions: an
// xdr.LedgerKey, an xdr.LedgerEntry, or either as base64 XDR, raw bytes or a
// decoded *lens.Value.
func AssertKeyEvicted(t TB, lcm Value, key Value) bool {
	t.Helper()
	const assertion = "AssertKeyEvicted"

	meta, ok := ledgerCloseMetaFrom(t, assertion, lcm)
	if !ok {
		return false
	}
	raw, available := ledgerEvictedKeys(meta)
	if !available {
		t.Errorf("%s: a LedgerCloseMeta V%d does not record evicted keys; eviction was introduced "+
			"with LedgerCloseMeta V1", assertion, meta.V)
		return false
	}
	want, ok := resolveLedgerKey(t, assertion, key)
	if !ok {
		return false
	}

	gotSet := make(map[string]string, len(raw))
	for _, evicted := range raw {
		id, err := ledgerKeyID(evicted)
		if err != nil {
			t.Errorf("%s: an evicted key could not be read: %v", assertion, err)
			return false
		}
		gotSet[id] = describeLedgerKey(evicted)
	}
	if _, found := gotSet[want.keyID]; found {
		return true
	}

	t.Errorf("%s: %s was not evicted\n\nevicted keys present (%d):\n%s",
		assertion, want.label, len(gotSet), describeKeySet(gotSet))
	return false
}

// AssertLiveSorobanStateSize checks that the ledger's live Soroban state size
// falls within [min, max], inclusive, in bytes.
//
// A LedgerCloseMeta V0 does not record the size, so the assertion reports that
// the field is unavailable rather than treating it as zero.
func AssertLiveSorobanStateSize(t TB, lcm Value, minimum, maximum uint64) bool {
	t.Helper()
	const assertion = "AssertLiveSorobanStateSize"

	if minimum > maximum {
		t.Errorf("%s: min %d is greater than max %d; the bounds are reversed", assertion, minimum, maximum)
		return false
	}

	meta, ok := ledgerCloseMetaFrom(t, assertion, lcm)
	if !ok {
		return false
	}
	got, available := ledgerLiveSorobanStateSize(meta)
	if !available {
		t.Errorf("%s: a LedgerCloseMeta V%d does not record the live Soroban state size; "+
			"the field was introduced with LedgerCloseMeta V1", assertion, meta.V)
		return false
	}
	if got >= minimum && got <= maximum {
		return true
	}

	t.Errorf("%s: ledger %d live Soroban state is %d byte(s), want between %d and %d",
		assertion, safeLedgerSequence(meta), got, minimum, maximum)
	return false
}

// AssertTransactionInLedger checks that the ledger recorded the transaction
// with the given hash.
//
// txHash accepts a hex string (with or without a 0x prefix), an xdr.Hash or
// 32 raw bytes. The assertion accepts any LedgerCloseMeta arm.
func AssertTransactionInLedger(t TB, lcm Value, txHash Value) bool {
	t.Helper()
	const assertion = "AssertTransactionInLedger"

	if _, err := TransactionMetaFromLedger(lcm, txHash); err != nil {
		t.Errorf("%s: %v", assertion, err)
		return false
	}
	return true
}

// AssertUpgradeApplied checks that the ledger applied the given upgrade.
//
// upgradeType accepts a name — "protocol", "base_fee", "max_tx_set_size",
// "base_reserve", "flags", "config" or "max_soroban_tx_set_size" — an
// xdr.LedgerUpgradeType, or an xdr.LedgerUpgrade whose type is checked.
func AssertUpgradeApplied(t TB, lcm Value, upgradeType Value) bool {
	t.Helper()
	const assertion = "AssertUpgradeApplied"

	meta, ok := ledgerCloseMetaFrom(t, assertion, lcm)
	if !ok {
		return false
	}
	upgrades, available := ledgerUpgrades(meta)
	if !available {
		t.Errorf("%s: a LedgerCloseMeta V%d is empty, so its upgrades could not be read", assertion, meta.V)
		return false
	}

	var (
		want xdr.LedgerUpgradeType
		err  error
	)
	if !guard(t, assertion, func() { want, err = upgradeTypeFrom(upgradeType) }) {
		return false
	}
	if err != nil {
		t.Errorf("%s: %v", assertion, err)
		return false
	}

	for _, upgrade := range upgrades {
		if upgrade.Upgrade.Type == want {
			return true
		}
	}

	t.Errorf("%s: ledger %d did not apply a %s upgrade\n\n%s",
		assertion, safeLedgerSequence(meta), ledgerUpgradeTypeName(want), describeLedgerUpgrades(upgrades))
	return false
}

// describeLedgerUpgrades renders the upgrades a ledger applied.
func describeLedgerUpgrades(upgrades []xdr.UpgradeEntryMeta) string {
	if len(upgrades) == 0 {
		return "the ledger applied no upgrades"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "upgrades applied (%d):\n", len(upgrades))
	for i, upgrade := range upgrades {
		fmt.Fprintf(&b, "  [%d] %s", i, ledgerUpgradeTypeName(upgrade.Upgrade.Type))
		if value := describeLedgerUpgradeValue(upgrade.Upgrade); value != "" {
			fmt.Fprintf(&b, " → %s", value)
		}
		if i < len(upgrades)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// describeLedgerUpgradeValue renders the new value an upgrade carries, when
// the arm has one.
func describeLedgerUpgradeValue(upgrade xdr.LedgerUpgrade) (value string) {
	defer func() {
		if recover() != nil {
			value = ""
		}
	}()

	switch upgrade.Type {
	case xdr.LedgerUpgradeTypeLedgerUpgradeVersion:
		if upgrade.NewLedgerVersion != nil {
			return fmt.Sprintf("%d", *upgrade.NewLedgerVersion)
		}
	case xdr.LedgerUpgradeTypeLedgerUpgradeBaseFee:
		if upgrade.NewBaseFee != nil {
			return fmt.Sprintf("%d", *upgrade.NewBaseFee)
		}
	case xdr.LedgerUpgradeTypeLedgerUpgradeMaxTxSetSize:
		if upgrade.NewMaxTxSetSize != nil {
			return fmt.Sprintf("%d", *upgrade.NewMaxTxSetSize)
		}
	case xdr.LedgerUpgradeTypeLedgerUpgradeBaseReserve:
		if upgrade.NewBaseReserve != nil {
			return fmt.Sprintf("%d", *upgrade.NewBaseReserve)
		}
	case xdr.LedgerUpgradeTypeLedgerUpgradeFlags:
		if upgrade.NewFlags != nil {
			return fmt.Sprintf("%d", *upgrade.NewFlags)
		}
	case xdr.LedgerUpgradeTypeLedgerUpgradeConfig:
		if upgrade.NewConfig != nil {
			return fmt.Sprintf("hash %x", upgrade.NewConfig.ContentHash)
		}
	case xdr.LedgerUpgradeTypeLedgerUpgradeMaxSorobanTxSetSize:
		if upgrade.NewMaxSorobanTxSetSize != nil {
			return fmt.Sprintf("%d", *upgrade.NewMaxSorobanTxSetSize)
		}
	}
	return ""
}
