package focus

import (
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// Upgrade is one protocol upgrade a test wants to find applied in a ledger —
// a new protocol version, base fee, max transaction set size, base reserve,
// flags, a config-setting change, or the max Soroban transaction set size.
// Build one with the UpgradeVersion, UpgradeBaseFee, UpgradeMaxTxSetSize,
// UpgradeBaseReserve, UpgradeFlags, UpgradeConfig or
// UpgradeMaxSorobanTxSetSize constructor, matching the arm the protocol's own
// xdr.LedgerUpgrade union carries.
type Upgrade struct {
	kind xdr.LedgerUpgradeType
	// value is the upgrade's uint32 payload, for every arm except
	// UpgradeConfig, whose payload is configKey instead.
	value uint32
	// configKey is the ConfigUpgradeSetKey payload of an UpgradeConfig
	// upgrade.
	configKey xdr.ConfigUpgradeSetKey
}

// UpgradeVersion wants a protocol version upgrade to newVersion.
func UpgradeVersion(newVersion uint32) Upgrade {
	return Upgrade{kind: xdr.LedgerUpgradeTypeLedgerUpgradeVersion, value: newVersion}
}

// UpgradeBaseFee wants a base-fee upgrade to newBaseFee, in stroops.
func UpgradeBaseFee(newBaseFee uint32) Upgrade {
	return Upgrade{kind: xdr.LedgerUpgradeTypeLedgerUpgradeBaseFee, value: newBaseFee}
}

// UpgradeMaxTxSetSize wants a max-transaction-set-size upgrade to
// newMaxTxSetSize.
func UpgradeMaxTxSetSize(newMaxTxSetSize uint32) Upgrade {
	return Upgrade{kind: xdr.LedgerUpgradeTypeLedgerUpgradeMaxTxSetSize, value: newMaxTxSetSize}
}

// UpgradeBaseReserve wants a base-reserve upgrade to newBaseReserve, in
// stroops.
func UpgradeBaseReserve(newBaseReserve uint32) Upgrade {
	return Upgrade{kind: xdr.LedgerUpgradeTypeLedgerUpgradeBaseReserve, value: newBaseReserve}
}

// UpgradeFlags wants a network-flags upgrade to newFlags.
func UpgradeFlags(newFlags uint32) Upgrade {
	return Upgrade{kind: xdr.LedgerUpgradeTypeLedgerUpgradeFlags, value: newFlags}
}

// UpgradeConfig wants a config-setting upgrade identified by key.
func UpgradeConfig(key xdr.ConfigUpgradeSetKey) Upgrade {
	return Upgrade{kind: xdr.LedgerUpgradeTypeLedgerUpgradeConfig, configKey: key}
}

// UpgradeMaxSorobanTxSetSize wants a max-Soroban-transaction-set-size upgrade
// to newMaxSorobanTxSetSize.
func UpgradeMaxSorobanTxSetSize(newMaxSorobanTxSetSize uint32) Upgrade {
	return Upgrade{kind: xdr.LedgerUpgradeTypeLedgerUpgradeMaxSorobanTxSetSize, value: newMaxSorobanTxSetSize}
}

// equals reports whether u matches got, the upgrade actually applied.
func (u Upgrade) equals(got xdr.LedgerUpgrade) bool {
	if got.Type != u.kind {
		return false
	}
	switch u.kind {
	case xdr.LedgerUpgradeTypeLedgerUpgradeVersion:
		v, ok := got.GetNewLedgerVersion()
		return ok && uint32(v) == u.value
	case xdr.LedgerUpgradeTypeLedgerUpgradeBaseFee:
		v, ok := got.GetNewBaseFee()
		return ok && uint32(v) == u.value
	case xdr.LedgerUpgradeTypeLedgerUpgradeMaxTxSetSize:
		v, ok := got.GetNewMaxTxSetSize()
		return ok && uint32(v) == u.value
	case xdr.LedgerUpgradeTypeLedgerUpgradeBaseReserve:
		v, ok := got.GetNewBaseReserve()
		return ok && uint32(v) == u.value
	case xdr.LedgerUpgradeTypeLedgerUpgradeFlags:
		v, ok := got.GetNewFlags()
		return ok && uint32(v) == u.value
	case xdr.LedgerUpgradeTypeLedgerUpgradeConfig:
		v, ok := got.GetNewConfig()
		return ok && v == u.configKey
	case xdr.LedgerUpgradeTypeLedgerUpgradeMaxSorobanTxSetSize:
		v, ok := got.GetNewMaxSorobanTxSetSize()
		return ok && uint32(v) == u.value
	default:
		return false
	}
}

// describe renders an upgrade the way describeLedgerUpgrade renders the ones
// actually applied, so failure messages compare like with like.
func (u Upgrade) describe() string {
	return describeLedgerUpgradeFields(u.kind, func() (uint32, bool) {
		switch u.kind {
		case xdr.LedgerUpgradeTypeLedgerUpgradeConfig:
			return 0, false
		default:
			return u.value, true
		}
	}, u.configKey, u.kind == xdr.LedgerUpgradeTypeLedgerUpgradeConfig)
}

// AssertLedgerUpgrades checks that meta's ledger carries exactly the wanted
// upgrades, in the order given.
//
// It accepts any LedgerCloseMeta — V0, V1 or V2 alike — and reads through
// xdr.LedgerCloseMeta's own UpgradesProcessing accessor, which already
// switches on the arm.
//
// Use AssertLedgerUpgradesUnordered when the test does not care about the
// order the upgrades were applied in, only that each one was.
func AssertLedgerUpgrades(t TB, meta Value, want ...Upgrade) bool {
	t.Helper()
	const assertion = "AssertLedgerUpgrades"
	return checkLedgerUpgrades(t, assertion, meta, want, false)
}

// AssertLedgerUpgradesUnordered checks that meta's ledger carries exactly the
// wanted upgrades, regardless of the order they were applied in.
//
// A ledger with two upgrades of different kinds applies them in a fixed
// protocol order, not the order a test happens to list them in; this
// assertion lets a test name them in whichever order is convenient.
func AssertLedgerUpgradesUnordered(t TB, meta Value, want ...Upgrade) bool {
	t.Helper()
	const assertion = "AssertLedgerUpgradesUnordered"
	return checkLedgerUpgrades(t, assertion, meta, want, true)
}

func checkLedgerUpgrades(t TB, assertion string, metaVal Value, want []Upgrade, unordered bool) bool {
	t.Helper()

	meta, ok := ledgerCloseMetaFrom(t, assertion, metaVal)
	if !ok {
		return false
	}

	var applied []xdr.UpgradeEntryMeta
	if !guard(t, assertion, func() { applied = meta.UpgradesProcessing() }) {
		return false
	}
	got := make([]xdr.LedgerUpgrade, len(applied))
	for i, a := range applied {
		got[i] = a.Upgrade
	}

	ok, err := matchUpgrades(got, want, unordered)
	if err == nil && ok {
		return true
	}

	var b strings.Builder
	if err != nil {
		fmt.Fprintf(&b, "%s: could not read an applied upgrade: %v\n\n", assertion, err)
	} else {
		fmt.Fprintf(&b, "%s: ledger %d's applied upgrades do not match\n\n", assertion, ledgerSeqOf(meta))
	}
	b.WriteString(describeUpgradeList("got", got))
	b.WriteString("\n")
	b.WriteString(describeWantedUpgradeList(want))
	t.Errorf("%s", b.String())
	return false
}

// matchUpgrades reports whether got is exactly want, positionally or as an
// unordered multiset.
func matchUpgrades(got []xdr.LedgerUpgrade, want []Upgrade, unordered bool) (ok bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("internal error while comparing upgrades: %v", r)
		}
	}()

	if len(got) != len(want) {
		return false, nil
	}
	if !unordered {
		for i, w := range want {
			if !w.equals(got[i]) {
				return false, nil
			}
		}
		return true, nil
	}

	used := make([]bool, len(got))
	for _, w := range want {
		found := false
		for i, g := range got {
			if used[i] {
				continue
			}
			if w.equals(g) {
				used[i] = true
				found = true
				break
			}
		}
		if !found {
			return false, nil
		}
	}
	return true, nil
}

// describeUpgradeList renders the upgrades actually applied, in order.
func describeUpgradeList(label string, upgrades []xdr.LedgerUpgrade) string {
	if len(upgrades) == 0 {
		return fmt.Sprintf("  %s: no upgrades applied", label)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  %s (%d):\n", label, len(upgrades))
	for i, u := range upgrades {
		fmt.Fprintf(&b, "    [%d] %s\n", i, describeLedgerUpgrade(u))
	}
	return strings.TrimRight(b.String(), "\n")
}

// describeWantedUpgradeList renders the upgrades a test wanted, in order.
func describeWantedUpgradeList(want []Upgrade) string {
	if len(want) == 0 {
		return "  want: no upgrades"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "  want (%d):\n", len(want))
	for i, w := range want {
		fmt.Fprintf(&b, "    [%d] %s\n", i, w.describe())
	}
	return strings.TrimRight(b.String(), "\n")
}

// describeLedgerUpgrade renders one applied upgrade for a failure message. It
// calls generated union accessors, so a caller running outside a guard must
// not pass a malformed value.
func describeLedgerUpgrade(u xdr.LedgerUpgrade) string {
	switch u.Type {
	case xdr.LedgerUpgradeTypeLedgerUpgradeVersion:
		v, _ := u.GetNewLedgerVersion()
		return fmt.Sprintf("version -> %d", uint32(v))
	case xdr.LedgerUpgradeTypeLedgerUpgradeBaseFee:
		v, _ := u.GetNewBaseFee()
		return fmt.Sprintf("base fee -> %d", uint32(v))
	case xdr.LedgerUpgradeTypeLedgerUpgradeMaxTxSetSize:
		v, _ := u.GetNewMaxTxSetSize()
		return fmt.Sprintf("max tx set size -> %d", uint32(v))
	case xdr.LedgerUpgradeTypeLedgerUpgradeBaseReserve:
		v, _ := u.GetNewBaseReserve()
		return fmt.Sprintf("base reserve -> %d", uint32(v))
	case xdr.LedgerUpgradeTypeLedgerUpgradeFlags:
		v, _ := u.GetNewFlags()
		return fmt.Sprintf("flags -> %d", uint32(v))
	case xdr.LedgerUpgradeTypeLedgerUpgradeConfig:
		v, _ := u.GetNewConfig()
		return fmt.Sprintf("config setting -> %s", describeConfigUpgradeSetKey(v))
	case xdr.LedgerUpgradeTypeLedgerUpgradeMaxSorobanTxSetSize:
		v, _ := u.GetNewMaxSorobanTxSetSize()
		return fmt.Sprintf("max soroban tx set size -> %d", uint32(v))
	default:
		return fmt.Sprintf("unknown upgrade type %d", int32(u.Type))
	}
}

// describeLedgerUpgradeFields renders a wanted upgrade from its kind and
// payload, sharing the same wording describeLedgerUpgrade uses for an
// applied one.
func describeLedgerUpgradeFields(
	kind xdr.LedgerUpgradeType, value func() (uint32, bool), configKey xdr.ConfigUpgradeSetKey, isConfig bool,
) string {
	if isConfig {
		return fmt.Sprintf("config setting -> %s", describeConfigUpgradeSetKey(configKey))
	}
	v, _ := value()
	switch kind {
	case xdr.LedgerUpgradeTypeLedgerUpgradeVersion:
		return fmt.Sprintf("version -> %d", v)
	case xdr.LedgerUpgradeTypeLedgerUpgradeBaseFee:
		return fmt.Sprintf("base fee -> %d", v)
	case xdr.LedgerUpgradeTypeLedgerUpgradeMaxTxSetSize:
		return fmt.Sprintf("max tx set size -> %d", v)
	case xdr.LedgerUpgradeTypeLedgerUpgradeBaseReserve:
		return fmt.Sprintf("base reserve -> %d", v)
	case xdr.LedgerUpgradeTypeLedgerUpgradeFlags:
		return fmt.Sprintf("flags -> %d", v)
	case xdr.LedgerUpgradeTypeLedgerUpgradeMaxSorobanTxSetSize:
		return fmt.Sprintf("max soroban tx set size -> %d", v)
	default:
		return fmt.Sprintf("unknown upgrade type %d", int32(kind))
	}
}

// describeConfigUpgradeSetKey renders a config upgrade's identifying key.
func describeConfigUpgradeSetKey(key xdr.ConfigUpgradeSetKey) string {
	return fmt.Sprintf("contract %s hash %x", shorten(contractAddressString(key.ContractId)), key.ContentHash)
}

// contractAddressString renders a contract id as a hex string, which is
// enough to identify a config upgrade set key without pulling in strkey
// contract address derivation here.
func contractAddressString(id xdr.ContractId) string {
	return fmt.Sprintf("%x", [32]byte(id))
}

// AssertLedgerUpgradeVersion checks that meta's ledger applied a protocol
// version upgrade to wantVersion, among whatever other upgrades it may have
// applied.
func AssertLedgerUpgradeVersion(t TB, meta Value, wantVersion uint32) bool {
	t.Helper()
	return assertOneLedgerUpgrade(t, "AssertLedgerUpgradeVersion", meta, UpgradeVersion(wantVersion))
}

// AssertLedgerUpgradeBaseFee checks that meta's ledger applied a base-fee
// upgrade to wantBaseFee, among whatever other upgrades it may have applied.
func AssertLedgerUpgradeBaseFee(t TB, meta Value, wantBaseFee uint32) bool {
	t.Helper()
	return assertOneLedgerUpgrade(t, "AssertLedgerUpgradeBaseFee", meta, UpgradeBaseFee(wantBaseFee))
}

// AssertLedgerUpgradeBaseReserve checks that meta's ledger applied a
// base-reserve upgrade to wantBaseReserve, among whatever other upgrades it
// may have applied.
func AssertLedgerUpgradeBaseReserve(t TB, meta Value, wantBaseReserve uint32) bool {
	t.Helper()
	return assertOneLedgerUpgrade(t, "AssertLedgerUpgradeBaseReserve", meta, UpgradeBaseReserve(wantBaseReserve))
}

// AssertLedgerUpgradeConfig checks that meta's ledger applied a config-setting
// upgrade identified by wantKey, among whatever other upgrades it may have
// applied.
func AssertLedgerUpgradeConfig(t TB, meta Value, wantKey xdr.ConfigUpgradeSetKey) bool {
	t.Helper()
	return assertOneLedgerUpgrade(t, "AssertLedgerUpgradeConfig", meta, UpgradeConfig(wantKey))
}

// assertOneLedgerUpgrade is the shared implementation behind the per-type
// upgrade assertions: it checks that one of meta's applied upgrades matches
// want, without requiring it to be the only one.
func assertOneLedgerUpgrade(t TB, assertion string, metaVal Value, want Upgrade) bool {
	t.Helper()

	meta, ok := ledgerCloseMetaFrom(t, assertion, metaVal)
	if !ok {
		return false
	}

	var applied []xdr.UpgradeEntryMeta
	if !guard(t, assertion, func() { applied = meta.UpgradesProcessing() }) {
		return false
	}

	var (
		found bool
		got   []xdr.LedgerUpgrade
	)
	if !guard(t, assertion, func() {
		for _, a := range applied {
			got = append(got, a.Upgrade)
			if want.equals(a.Upgrade) {
				found = true
			}
		}
	}) {
		return false
	}
	if found {
		return true
	}

	t.Errorf("%s: ledger %d applied no matching upgrade, want %s\n\n%s",
		assertion, ledgerSeqOf(meta), want.describe(), describeUpgradeList("got", got))
	return false
}
