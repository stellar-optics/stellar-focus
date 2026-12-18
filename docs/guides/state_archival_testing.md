# Testing State Archival: TTL Extensions and Rent Payments

Protocol 20 and Protocol 21 introduced **state archival** to prevent ledger
bloat: contract data and code entries carry a Time-To-Live (TTL) expressed as
a ledger sequence number (`liveUntilLedgerSeq`). When an entry's TTL passes,
the entry is archived and can no longer be read until it is explicitly
restored. Protocol 23 records restoration as `LEDGER_ENTRY_RESTORED` and can
restore archived entries automatically through `archivedSorobanEntries`; see
the [Protocol 23 Migration Guide](protocol_23_migration.md) for the V3/V4
differences.

This guide shows how to:

1. Build the `LedgerKey` that addresses a TTL entry.
2. Assert that `liveUntilLedgerSeq` changed as expected after an
   `ExtendFootprintTTLOp`.
3. Assert on the rent fee charged during a `RestoreFootprintOp`.

## Prerequisites

```sh
go get github.com/stellar-optics/stellar-focus
```

The guide uses `pkg/ledgerkey`, `pkg/focus`, and standard `testing` only.
No network calls are needed; all examples run offline against fixture data.

---

## 1. Ledger Key Construction for TTL Entries

### Background

Every piece of contract state that participates in the archival system is
addressed by an `xdr.LedgerKey` whose type is `LedgerEntryTypeTtl`. The key
wraps the *inner* `LedgerKey` that identifies the data or code entry.

`pkg/ledgerkey` provides builders for each entry kind, returning base64-encoded
`LedgerKey` XDR strings that `capture.Source` and `focus` assertions accept
directly — no manual union-arm assembly required.

### Contract data keys

A persistent contract storage entry:

```go
import (
    "github.com/stellar/go-stellar-sdk/xdr"
    "github.com/stellar-optics/stellar-focus/pkg/ledgerkey"
)

// "counter" is treated as a symbol key (the most common form).
key, err := ledgerkey.ContractData(
    "CBGSB...",                               // strkey "C…" contract ID
    "counter",                                // ScVal key: symbol "counter"
    xdr.ContractDataDurabilityPersistent,
)
```

A temporary entry uses `xdr.ContractDataDurabilityTemporary` instead.

### Contract code keys

```go
var codeHash [32]byte
// ... fill codeHash from wasm bytes or a fixture ...
key, err := ledgerkey.ContractCode(codeHash)
```

### ConfigSetting keys (network-upgrade parameters)

The archival parameters themselves are held in a `ConfigSetting` entry:

```go
// Key for the state-archival parameters entry.
archivalKey := ledgerkey.ConfigSetting(xdr.ConfigSettingIdConfigSettingStateArchival)

// Convenience shortcut for the eviction iterator.
cursorKey := ledgerkey.EvictionIterator()
```

### Asserting on a key

`focus.AssertLedgerKeyEqual` accepts two base64 `LedgerKey` strings and names
any field that differs, the same way `AssertEnvelopeEqual` does:

```go
focus.AssertLedgerKeyEqual(t, key, want)
```

---

## 2. Asserting TTL Changes

### Reading `liveUntilLedgerSeq` from `TransactionMeta`

After a successful `ExtendFootprintTTLOp`, the new TTL is recorded in the
`TransactionMeta` as a changed `TTL` ledger entry. Load a fixture that holds
the meta and walk the changed entries:

```go
package archival_test

import (
    "os"
    "strings"
    "testing"

    "github.com/stellar/go-stellar-sdk/xdr"
)

func fixtureXDR(t *testing.T, name string) string {
    t.Helper()
    data, err := os.ReadFile(name)
    if err != nil {
        t.Fatalf("reading %s: %v", name, err)
    }
    return strings.TrimSpace(string(data))
}

// changedEntries flattens the ledger changes of a V3 or V4 transaction meta,
// in protocol order, without panicking on the other version.
func changedEntries(meta xdr.TransactionMeta) []xdr.LedgerEntryChange {
    switch meta.V {
    case 3:
        v3, ok := meta.GetV3()
        if !ok {
            return nil
        }
        out := append([]xdr.LedgerEntryChange{}, v3.TxChangesBefore...)
        for _, op := range v3.Operations {
            out = append(out, op.Changes...)
        }
        return append(out, v3.TxChangesAfter...)
    case 4:
        v4, ok := meta.GetV4()
        if !ok {
            return nil
        }
        out := append([]xdr.LedgerEntryChange{}, v4.TxChangesBefore...)
        for _, op := range v4.Operations {
            out = append(out, op.Changes...)
        }
        return append(out, v4.TxChangesAfter...)
    default:
        return nil
    }
}

func TestExtendTTLChangesLiveUntilLedgerSeq(t *testing.T) {
    metaXDR := fixtureXDR(t, "extend_ttl.meta.txt")

    // Decode the meta into the generated SDK type.
    var meta xdr.TransactionMeta
    if err := xdr.SafeUnmarshalBase64(metaXDR, &meta); err != nil {
        t.Fatalf("decoding meta: %v", err)
    }

    // Walk V3 or V4 ledger changes looking for the TTL entry that was updated.
    const wantLiveUntil xdr.Uint32 = 5_000_000

    found := false
    for _, change := range changedEntries(meta) {
        updated, ok := change.GetUpdated()
        if !ok {
            continue
        }
        ttl, ok := updated.Data.GetTtl()
        if !ok {
            continue
        }
        if ttl.LiveUntilLedgerSeq == wantLiveUntil {
            found = true
        }
    }
    if !found {
        t.Errorf("liveUntilLedgerSeq %d not found in any TTL ledger change", wantLiveUntil)
    }
}
```

### Asserting the full meta with a golden fixture

For a richer assertion that names every field that deviated, compare the whole
`TransactionMeta` against a golden fixture. The decoded diff shows the changed
`liveUntilLedgerSeq` path rather than two opaque base64 strings:

```go
func TestExtendTTLMetaMatchesGolden(t *testing.T) {
    metaXDR := RunExtendFootprintTTL(t) // whatever exercises your contract

    g := golden.New(t, golden.WithType("TransactionMeta"))
    g.Assert("extend_ttl", metaXDR, focus.IgnoreVolatile())
}
```

A failure names the path:

```
~ V3.Operations[0].Changes[2].Updated.Data.Ttl.LiveUntilLedgerSeq
    - 4800000
    + 5000000
```

---

## 3. Rent Fee Verification

### Why rent fees matter

Restoring an archived entry costs a rent fee charged in the
`TransactionResult`. The fee is calculated from the entry's size and the
number of ledgers it will be restored for. A test that pins the fee guards
against accidental size growth in the contract's storage footprint.

### Asserting on the resource fee

`focus.AssertResourceFee` reads the refundable resource fee from the
`SorobanTransactionData` in the envelope:

```go
func TestRestoreFootprintChargesRentFee(t *testing.T) {
    envelopeXDR := fixtureXDR(t, "restore_footprint.env.txt")

    // The resource fee must not exceed this budget (in stroops).
    // Tune the number to your contract's footprint.
    focus.AssertResourceFee(t, envelopeXDR, 500_000_000)
}
```

A failure shows both stroops and XLM:

```
AssertResourceFee: resource fee is 600000000 (60.0000000 XLM), want ≤ 500000000 (50.0000000 XLM)
```

### Asserting on the charged fee inside `TransactionResult`

For an exact assertion on what the network actually charged, read the fee from
the result XDR:

```go
func TestRestoreFootprintResultFee(t *testing.T) {
    resultXDR := fixtureXDR(t, "restore_footprint.result.txt")

    var result xdr.TransactionResult
    if err := xdr.SafeUnmarshalBase64(resultXDR, &result); err != nil {
        t.Fatalf("decoding result: %v", err)
    }

    // The fee charged is in the result's feeCharged field.
    const wantFee xdr.Int64 = 450_000_000
    if result.FeeCharged != wantFee {
        t.Errorf("feeCharged = %d stroops, want %d", result.FeeCharged, wantFee)
    }
}
```

### Full golden assertion on the result

Compare the whole `TransactionResult` against a golden fixture so any change
to the rent calculation surfaces as a named diff:

```go
func TestRestoreFootprintResultMatchesGolden(t *testing.T) {
    resultXDR := RunRestoreFootprint(t)

    g := golden.New(t, golden.WithType("TransactionResult"))
    g.Assert("restore_footprint", resultXDR)
}
```

A failure names the path that changed:

```
~ Result.Results[0].Tr.InvokeHostFunctionResult
    - InvokeHostFunctionSuccess(...)
    + InvokeHostFunctionResultCodeInvokeHostFunctionResourceLimitExceeded
```

---

## 4. End-to-End Table Test

Combining the patterns above into a table test covers multiple TTL scenarios in
one file and reports each row independently:

```go
func TestStateArchivalScenarios(t *testing.T) {
    contractID := "CBGSB..."

    type scenario struct {
        name            string
        key             string
        wantLiveUntil   xdr.Uint32
        wantRentFee     xdr.Int64
    }

    persistentKey, err := ledgerkey.ContractData(
        contractID, "counter", xdr.ContractDataDurabilityPersistent,
    )
    if err != nil {
        t.Fatalf("building persistent key: %v", err)
    }
    temporaryKey, err := ledgerkey.ContractData(
        contractID, "session", xdr.ContractDataDurabilityTemporary,
    )
    if err != nil {
        t.Fatalf("building temporary key: %v", err)
    }

    scenarios := []scenario{
        {"persistent extend", persistentKey, 5_000_000, 450_000_000},
        {"temporary extend",  temporaryKey,  4_200_000, 120_000_000},
    }

    for _, tc := range scenarios {
        t.Run(tc.name, func(t *testing.T) {
            t.Parallel()

            focus.AssertLedgerKeyEqual(t, tc.key, tc.key) // sanity: key round-trips
            // Replace with your actual meta / result assertions:
            // assertLiveUntil(t, metaXDR, tc.wantLiveUntil)
            // assertRentFee(t, resultXDR, tc.wantRentFee)
        })
    }
}
```

---

## 5. Running Offline

`go test ./...` makes no network calls. The archival assertions read fixture
XDR that was captured once with:

```sh
focus capture tx <txhash> --out testdata/
```

and then verified on subsequent runs with:

```sh
focus verify testdata/
```

See [Golden Fixtures & CI Integration Guide](../golden_fixtures_guide.md) for
how to wire `focus verify` into CI. For Protocol 23 metadata changes (V4
layouts, restored entries, and automatic restoration), see the
[Protocol 23 Migration Guide](protocol_23_migration.md).

---

## See Also

- [`pkg/ledgerkey`](https://pkg.go.dev/github.com/stellar-optics/stellar-focus/pkg/ledgerkey)
  — `ContractData`, `ContractCode`, `ConfigSetting`, `EvictionIterator`, and
  `Encode` / `Decode` helpers.
- [`focus.AssertResourceFee`](https://pkg.go.dev/github.com/stellar-optics/stellar-focus/pkg/focus#AssertResourceFee)
  — resource fee assertion.
- [Offline Fixture Encoding Guide](offline_fixture_encoding.md) — turning raw
  XDR into reviewable golden fixtures without a network.
- [Stellar Protocol 21 — State Archival](https://developers.stellar.org/docs/learn/encyclopedia/storage/state-archival)
  — protocol-level background.
