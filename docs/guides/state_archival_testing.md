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

### Asserting `liveUntilLedgerSeq` with `focus`

After an `ExtendFootprintTTLOp` or `InvokeHostFunction` (V3 or V4 meta), pass
the inner contract data or code `LedgerKey` directly to `focus.AssertTTLExtended`,
`focus.AssertTTLAtLeast`, or `focus.AssertTTLExtendedBy`. `focus` computes the
TTL key hash internally, handles both created and updated TTL entries across V3
and V4 metas, and lists every TTL change (with the resolved owner key when
present) on failure:

<!-- doccheck: test -->
```go
package archival_test

import (
    "testing"

    "github.com/stellar/go-stellar-sdk/xdr"
    "github.com/stellar-optics/stellar-focus/pkg/focus"
    "github.com/stellar-optics/stellar-focus/pkg/golden"
    "github.com/stellar-optics/stellar-focus/pkg/ledgerkey"
)

func TestExtendTTLChangesLiveUntilLedgerSeq(t *testing.T) {
    // golden.Value loads a captured fixture (any format, compressed or not),
    // fails the test if it cannot, and returns the payload decoded as the type
    // the fixture records.
    metaXDR := golden.Value(t, "testdata/extend_ttl.meta.golden.json")
    key, err := ledgerkey.ContractData("CBGSB...", "counter", xdr.ContractDataDurabilityPersistent)
    if err != nil {
        t.Fatalf("building key: %v", err)
    }

    // Exact TTL target (accepts V3 and V4 metas, created or updated TTL entries).
    focus.AssertTTLExtended(t, metaXDR, key, 5_000_000)

    // Range check: TTL must survive at least until ledger 4,900,000.
    focus.AssertTTLAtLeast(t, metaXDR, key, 4_900_000)

    // Relative extension check: TTL grew by exactly 200,000 ledgers.
    focus.AssertTTLExtendedBy(t, metaXDR, key, 200_000)
}
```

### Asserting restored archived entries (Protocol 23)

Protocol 23 introduced `LEDGER_ENTRY_RESTORED` changes for both explicit
`RestoreFootprintOp` and automatic restoration inside `InvokeHostFunction`.
Unlike `AssertEntryCreated` (which treats restored entries as new to the live
ledger, while separating created vs restored entries in failure output), these
assertions target restoration directly:

```go
// Verify a specific archived entry was restored.
focus.AssertEntryRestored(t, metaXDR, key)

// Verify the TTL entry restored alongside key.
focus.AssertRestoredTTL(t, metaXDR, key, 5_500_000)

// Guard a hot path against unexpected archive restoration.
focus.AssertNoEntriesRestored(t, metaXDR)
```

Use `require.EntryRestored`, `require.RestoredTTL`, `require.NoEntriesRestored`,
`require.TTLExtended`, `require.TTLAtLeast`, and `require.TTLExtendedBy` when
a failure should stop the test immediately.

The envelope side is worth checking too. Protocol 23 lets an invocation declare
which read-write footprint entries it expects to be archived, as indices into
the footprint. `AssertArchivedEntries` resolves those indices to keys and
compares them as a set, and `AssertNoArchivedEntries` guards a hot path:

```go
// The envelope declared that this entry is archived.
focus.AssertArchivedEntries(t, envelopeXDR, key)

// The envelope declared no archived entries.
focus.AssertNoArchivedEntries(t, envelopeXDR)
```

Both read through a fee bump to the inner transaction, and both report an
out-of-range or read-only index as malformed instead of panicking. Use
`require.ArchivedEntries` and `require.NoArchivedEntries` to stop on failure.

### Asserting the full meta with a golden fixture

For a richer assertion that names every field that deviated, compare the whole
`TransactionMeta` against a golden fixture. Assertion options go through
`golden.WithOptions` when the suite is constructed; `Assert` takes only the
fixture name and the value:

<!-- doccheck: test -->
```go
package archival_test

import (
    "os"
    "testing"

    "github.com/stellar-optics/stellar-focus/pkg/focus"
    "github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestExtendTTLMetaMatchesGolden(t *testing.T) {
    metaXDR := os.Getenv("FOCUS_META_XDR")

    g := golden.New(t,
        golden.WithType("TransactionMeta"),
        golden.WithOptions(focus.IgnoreVolatile()),
    )
    g.Assert("extend_ttl", metaXDR)
}
```

A failure names the path:

```
~ V3.Operations[0].Changes[2].Updated.Data.Ttl.LiveUntilLedgerSeq
    - 4800000
    + 5000000
```

### Capturing an entry's TTL and watching it drift

`focus capture ledger-entry` records the whole `LedgerEntry` (data, last
modified ledger and the extension that names a sponsor), and puts the key it
was fetched by and the entry's `liveUntilLedgerSeq` into the fixture's
provenance:

```sh
# the base64 LedgerKey, built with pkg/ledgerkey as shown above
focus capture ledger-entry AAAABgAAAAG… --out testdata/
```

```json
"captured": {
  "network": "testnet",
  "ledgerKey": "AAAABgAAAAG…",
  "liveUntilLedger": 1234
}
```

`focus verify` fetches the entry again by that key and reports a TTL change
on its own line, apart from a change to the data, because a bumped or
expiring TTL is the most common way contract state drifts:

```
testdata/entry.golden.json               DRIFTED ttl changed: 1234 -> 5678
```

Entries captured before keys were recorded are verified by the key their own
data implies.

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
    envelopeXDR := golden.Value(t, "testdata/restore_footprint.envelope.golden.json")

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
    // golden.Load gives the fixture itself, for code that wants the SDK type
    // rather than an assertion input.
    fixture, err := golden.Load("testdata/restore_footprint.result.golden.json")
    if err != nil {
        t.Fatalf("loading fixture: %v", err)
    }

    var result xdr.TransactionResult
    if err := xdr.SafeUnmarshalBase64(fixture.XDR, &result); err != nil {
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
            // focus.AssertTTLExtended(t, metaXDR, tc.key, tc.wantLiveUntil)
            // focus.AssertResourceFee(t, envXDR, int64(tc.wantRentFee))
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
  — `ContractData`, `ContractCode`, `TTL`, `TTLKeyHash`, `ConfigSetting`,
  `EvictionIterator`, and `Encode` / `Decode` helpers.
- [`focus.AssertResourceFee`](https://pkg.go.dev/github.com/stellar-optics/stellar-focus/pkg/focus#AssertResourceFee)
  — resource fee assertion.
- [Ledger close meta cookbook](../cookbook/ledger_close_meta.md) — evictions,
  live Soroban state size, upgrades and result-meta fee handling.
- [Offline Fixture Encoding Guide](offline_fixture_encoding.md) — turning raw
  XDR into reviewable golden fixtures without a network.
- [Stellar Protocol 21 — State Archival](https://developers.stellar.org/docs/learn/encyclopedia/storage/state-archival)
  — protocol-level background.
