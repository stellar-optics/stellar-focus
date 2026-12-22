package focus_test

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// upgradeLedgerVersion builds the applied LedgerUpgrade for a protocol
// version bump.
func upgradeLedgerVersion(v uint32) xdr.LedgerUpgrade {
	val := xdr.Uint32(v)
	return xdr.LedgerUpgrade{Type: xdr.LedgerUpgradeTypeLedgerUpgradeVersion, NewLedgerVersion: &val}
}

// upgradeLedgerBaseFee builds the applied LedgerUpgrade for a base-fee bump.
func upgradeLedgerBaseFee(v uint32) xdr.LedgerUpgrade {
	val := xdr.Uint32(v)
	return xdr.LedgerUpgrade{Type: xdr.LedgerUpgradeTypeLedgerUpgradeBaseFee, NewBaseFee: &val}
}

// upgradeLedgerBaseReserve builds the applied LedgerUpgrade for a
// base-reserve bump.
func upgradeLedgerBaseReserve(v uint32) xdr.LedgerUpgrade {
	val := xdr.Uint32(v)
	return xdr.LedgerUpgrade{Type: xdr.LedgerUpgradeTypeLedgerUpgradeBaseReserve, NewBaseReserve: &val}
}

// upgradeLedgerConfig builds the applied LedgerUpgrade for a config-setting
// upgrade.
func upgradeLedgerConfig(key xdr.ConfigUpgradeSetKey) xdr.LedgerUpgrade {
	return xdr.LedgerUpgrade{Type: xdr.LedgerUpgradeTypeLedgerUpgradeConfig, NewConfig: &key}
}

// metaWithUpgrades builds a V1 LedgerCloseMeta carrying the given applied
// upgrades, in order.
func metaWithUpgrades(t *testing.T, upgrades ...xdr.LedgerUpgrade) xdr.LedgerCloseMeta {
	t.Helper()
	entries := make([]xdr.UpgradeEntryMeta, len(upgrades))
	for i, u := range upgrades {
		entries[i] = xdr.UpgradeEntryMeta{Upgrade: u}
	}
	return xdr.LedgerCloseMeta{
		V: 1,
		V1: &xdr.LedgerCloseMetaV1{
			LedgerHeader:       xdr.LedgerHeaderHistoryEntry{Header: xdr.LedgerHeader{LedgerSeq: 1_000_000}},
			UpgradesProcessing: entries,
		},
	}
}

func TestAssertLedgerUpgrades(t *testing.T) {
	t.Parallel()

	t.Run("exact match, one upgrade", func(t *testing.T) {
		t.Parallel()
		meta := metaWithUpgrades(t, upgradeLedgerVersion(21))
		tb := focustest.New()
		if !focus.AssertLedgerUpgrades(tb, meta, focus.UpgradeVersion(21)) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("exact match, several upgrades in order", func(t *testing.T) {
		t.Parallel()
		meta := metaWithUpgrades(t, upgradeLedgerVersion(21), upgradeLedgerBaseFee(200))
		tb := focustest.New()
		if !focus.AssertLedgerUpgrades(tb, meta, focus.UpgradeVersion(21), focus.UpgradeBaseFee(200)) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("wrong order fails the ordered assertion", func(t *testing.T) {
		t.Parallel()
		meta := metaWithUpgrades(t, upgradeLedgerVersion(21), upgradeLedgerBaseFee(200))
		tb := focustest.New()
		if focus.AssertLedgerUpgrades(tb, meta, focus.UpgradeBaseFee(200), focus.UpgradeVersion(21)) {
			t.Fatal("assertion passed with upgrades in the wrong order")
		}
	})

	t.Run("wrong order passes the unordered assertion", func(t *testing.T) {
		t.Parallel()
		meta := metaWithUpgrades(t, upgradeLedgerVersion(21), upgradeLedgerBaseFee(200))
		tb := focustest.New()
		if !focus.AssertLedgerUpgradesUnordered(tb, meta, focus.UpgradeBaseFee(200), focus.UpgradeVersion(21)) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("wrong value", func(t *testing.T) {
		t.Parallel()
		meta := metaWithUpgrades(t, upgradeLedgerVersion(21))
		tb := focustest.New()
		if focus.AssertLedgerUpgrades(tb, meta, focus.UpgradeVersion(22)) {
			t.Fatal("assertion passed with the wrong version")
		}
		if !strings.Contains(tb.Output(), "version -> 21") || !strings.Contains(tb.Output(), "version -> 22") {
			t.Errorf("message does not show both the applied and wanted upgrades:\n%s", tb.Output())
		}
	})

	t.Run("missing an upgrade", func(t *testing.T) {
		t.Parallel()
		meta := metaWithUpgrades(t, upgradeLedgerVersion(21))
		tb := focustest.New()
		if focus.AssertLedgerUpgrades(tb, meta, focus.UpgradeVersion(21), focus.UpgradeBaseFee(200)) {
			t.Fatal("assertion passed with a missing upgrade")
		}
	})

	t.Run("extra upgrade not wanted", func(t *testing.T) {
		t.Parallel()
		meta := metaWithUpgrades(t, upgradeLedgerVersion(21), upgradeLedgerBaseFee(200))
		tb := focustest.New()
		if focus.AssertLedgerUpgrades(tb, meta, focus.UpgradeVersion(21)) {
			t.Fatal("assertion passed with an unexpected extra upgrade")
		}
	})

	t.Run("no upgrades applied, none wanted", func(t *testing.T) {
		t.Parallel()
		meta := metaWithUpgrades(t)
		tb := focustest.New()
		if !focus.AssertLedgerUpgrades(tb, meta) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("config upgrade", func(t *testing.T) {
		t.Parallel()
		key := xdr.ConfigUpgradeSetKey{ContentHash: xdr.Hash{1, 2, 3}}
		meta := metaWithUpgrades(t, upgradeLedgerConfig(key))
		tb := focustest.New()
		if !focus.AssertLedgerUpgrades(tb, meta, focus.UpgradeConfig(key)) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("accepts V0 and V2 arms too", func(t *testing.T) {
		t.Parallel()
		entry := xdr.UpgradeEntryMeta{Upgrade: upgradeLedgerVersion(21)}

		v0 := xdr.LedgerCloseMeta{V: 0, V0: &xdr.LedgerCloseMetaV0{UpgradesProcessing: []xdr.UpgradeEntryMeta{entry}}}
		tb := focustest.New()
		if !focus.AssertLedgerUpgrades(tb, v0, focus.UpgradeVersion(21)) {
			t.Errorf("V0: assertion failed unexpectedly:\n%s", tb.Output())
		}

		v2 := xdr.LedgerCloseMeta{V: 2, V2: &xdr.LedgerCloseMetaV2{UpgradesProcessing: []xdr.UpgradeEntryMeta{entry}}}
		tb2 := focustest.New()
		if !focus.AssertLedgerUpgrades(tb2, v2, focus.UpgradeVersion(21)) {
			t.Errorf("V2: assertion failed unexpectedly:\n%s", tb2.Output())
		}
	})
}

func TestAssertLedgerUpgradeVersion(t *testing.T) {
	t.Parallel()

	t.Run("found among other upgrades", func(t *testing.T) {
		t.Parallel()
		meta := metaWithUpgrades(t, upgradeLedgerBaseFee(200), upgradeLedgerVersion(23))
		tb := focustest.New()
		if !focus.AssertLedgerUpgradeVersion(tb, meta, 23) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("not found", func(t *testing.T) {
		t.Parallel()
		meta := metaWithUpgrades(t, upgradeLedgerBaseFee(200))
		tb := focustest.New()
		if focus.AssertLedgerUpgradeVersion(tb, meta, 21) {
			t.Fatal("assertion passed with no version upgrade applied")
		}
	})
}

func TestAssertLedgerUpgradeBaseFee(t *testing.T) {
	t.Parallel()
	meta := metaWithUpgrades(t, upgradeLedgerBaseFee(500))
	tb := focustest.New()
	if !focus.AssertLedgerUpgradeBaseFee(tb, meta, 500) {
		t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
	}
}

func TestAssertLedgerUpgradeBaseReserve(t *testing.T) {
	t.Parallel()
	meta := metaWithUpgrades(t, upgradeLedgerBaseReserve(5_000_000))
	tb := focustest.New()
	if !focus.AssertLedgerUpgradeBaseReserve(tb, meta, 5_000_000) {
		t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
	}
}

func TestAssertLedgerUpgradeConfig(t *testing.T) {
	t.Parallel()
	key := xdr.ConfigUpgradeSetKey{ContentHash: xdr.Hash{9, 9, 9}}
	meta := metaWithUpgrades(t, upgradeLedgerConfig(key))
	tb := focustest.New()
	if !focus.AssertLedgerUpgradeConfig(tb, meta, key) {
		t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
	}

	tb2 := focustest.New()
	other := xdr.ConfigUpgradeSetKey{ContentHash: xdr.Hash{1, 1, 1}}
	if focus.AssertLedgerUpgradeConfig(tb2, meta, other) {
		t.Fatal("assertion passed with a different config key")
	}
}
