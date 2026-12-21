# Protocol 23 Migration Guide for focus Users

Protocol 23 (Protocol 23 / `TransactionMetaV4`) changes the shape of the
transaction metadata and ledger-close metadata that Stellar produces. Tests
that used to compare a version 3 `TransactionMeta` will see a different decoded
tree after a re-capture, even when the transaction did the same thing.

This guide covers:

- what changed in each XDR shape `stellar-focus` reads;
- which `focus` assertions accept version 3 and version 4 metadata;
- what to do while the remaining Protocol 23 assertions are being added;
- how to re-capture fixtures, review the diff, and keep historical version 3
  fixtures valid.

All examples run offline. `focus` reads XDR that is already in memory or on
disk and never asks a network for an answer.

---

## 1. What changed in XDR shapes focus reads

### `TransactionMetaV4`

A version 4 transaction meta is the `V4` arm of `xdr.TransactionMeta`. The main
differences from `V3` are:

| Area | `TransactionMetaV3` | `TransactionMetaV4` |
|---|---|---|
| Operations | `Operations []OperationMeta` | `Operations []OperationMetaV2` |
| Per-operation contract events | Not present | `Operations[i].Events` |
| Transaction-level events | Not present | `Events []TransactionEvent` (stages `BeforeAllTxs`, `AfterTx`, `AfterAllTxs`) |
| Soroban section | `SorobanMeta *SorobanTransactionMeta` | `SorobanMeta *SorobanTransactionMetaV2` |
| Return value | `SorobanMeta.ReturnValue` is always an `ScVal` | `SorobanMeta.ReturnValue` is `*ScVal` and may be `nil` |
| Contract events | `SorobanMeta.Events` | `Operations[i].Events` and top-level `Events` |
| Diagnostic events | `SorobanMeta.DiagnosticEvents` | Top-level `DiagnosticEvents` |
| Ledger entry changes | `TxChangesBefore`, `Operations[i].Changes`, `TxChangesAfter` | Same placement, plus `LEDGER_ENTRY_RESTORED` entries |

The ledger-change placement did not move. `focus` flattens
`TxChangesBefore`, every operation's `Changes`, and `TxChangesAfter` in protocol
order, so the ledger-entry assertions work on both versions. A restored entry
carries `LedgerEntryChangeTypeLedgerEntryRestored` and the entry value in
`Restored`. `focus` treats a restored entry as created for
`AssertEntryCreated` / `StateCreated` and `AssertClaimableBalanceCreated`, and
includes it in balance and trustline movements.

### `SorobanTransactionMetaV2`

The version 4 Soroban section keeps the fee extension (`Ext`) but drops the
embedded `Events`, `ReturnValue`, and `DiagnosticEvents` fields:

- `ReturnValue` is optional because an invocation may return nothing or may
  fail before producing a value;
- contract events moved to the operation's `Events` or to the transaction's
  top-level `Events`;
- diagnostic events moved to `TransactionMetaV4.DiagnosticEvents`.

### Transaction-level fee events, CAP-67 events, and `LEDGER_ENTRY_RESTORED`

Protocol 23 records fee-related events and CAP-67 classic-operation events in
the version 4 transaction event stream. These events are not in the version 3
`SorobanMeta.Events` list. They appear in `TransactionMetaV4.Events`, with the
stage that says whether they ran before all transactions, after this
transaction, or after all transactions in the ledger.

`TransactionMetaV4` can also contain `LEDGER_ENTRY_RESTORED` changes. Automatic
restoration is requested from the envelope: the Soroban resources extension
carries `archivedSorobanEntries`, a list of read-write footprint indexes whose
entries are archived. When such an entry is used, the protocol restores it and
records the restoration in the meta. A test that compares the whole meta will
see entries it did not explicitly restore with `RestoreFootprintOp`.

### `LedgerCloseMetaV2` and `TransactionResultMetaV1`

Protocol 23 ledger-close metadata is `xdr.LedgerCloseMeta` version 2:

- `TxProcessing` is a slice of `TransactionResultMetaV1`, not the older
  `TransactionResultMeta`;
- each `TransactionResultMetaV1` carries `Result`, `FeeProcessing`,
  `TxApplyProcessing` (which is a `TransactionMeta`), and
  `PostTxApplyFeeProcessing`;
- fee processing changes before and after transaction application are separate
  from the `TxApplyProcessing` meta.

`focus.AssertLedgerCloseMetaProtocol` and `focus.AssertLedgerCloseTime` read
through `LedgerCloseMeta`'s version-independent accessors and accept `V0`, `V1`,
and `V2`. `focus` does not currently read `FeeProcessing` or
`PostTxApplyFeeProcessing`; the ledger-entry assertions read the
`TxApplyProcessing` transaction meta that tests pass to them.

### Parallel transaction sets

Protocol 23 can put transactions in parallel execution stages in the ledger
close metadata (`GeneralizedTransactionSet` -> phases -> `ParallelTxsComponent`).
`focus` assertions that take an envelope, result, or meta do not depend on the
transaction-set layout, and `LedgerCloseMeta` accessors such as
`CountTransactions` and `TransactionHash` understand both classic and parallel
phases.

---

## 2. Assertion support table

`V3` means the assertion reads `TransactionMetaV3`; `V4` means it reads
`TransactionMetaV4`. `Yes` means the assertion handles the version without
changes to the test. `No*` means the assertion exists but currently reads only
the version 3 placement of that field; see the notes below the table.

| Assertion | V3 support | V4 support |
|---|---|---|
| `AssertEntryCreated`, `AssertEntryModified`, `AssertEntryDeleted`, `AssertLedgerEntryState` | Yes | Yes |
| `AssertBalanceChanged`, `AssertBalanceChangeRange`, `AssertBalanceForfeited` | Yes | Yes |
| `AssertClaimableBalanceCreated`, `AssertClaimableBalanceRevoked` | Yes | Yes |
| `AssertClawbackClaimableBalanceMeta`, `AssertClawbackRevocation` | Yes | Yes |
| `AssertConstructorState`, `AssertContractOwner`, `AssertContractInstanceOwner` | Yes | Yes |
| `AssertContractDataDurability` | Yes | Yes |
| `AssertEntrySponsoredBy`, `AssertSponsorshipTransition` | Yes | Yes |
| `AssertOfferCreated`, `AssertTradeExecuted`, `AssertTradeVolume` | Yes | Yes |
| `AssertAccountDataEqual`, `AssertAccountDataEqualFor`, `AssertAccountDataDeleted` | Yes | Yes |
| `AssertSignersEqual`, `AssertThresholdsEqual` | Yes | Yes |
| `AssertTrustlineModified`, `AssertTrustlineFlags`, `AssertSetTrustLineFlags` | Yes | Yes |
| `AssertLiquidityPoolDeposit`, `AssertLiquidityPoolWithdraw`, `AssertLiquidityPoolWithdrawal`, `AssertLiquidityPoolShares` | Yes | Yes |
| `AssertDiagnosticEventEmitted`, `AssertDiagnosticEventOrder`, `AssertDiagnosticEventTimeline`, `DiagnosticEvents` | Yes | Yes |
| `AssertContractLogMessage` | Yes | Yes |
| `AssertContractError` | Yes | Yes |
| `AssertContractPanicReason`, `AssertContractTrappedWith` | Yes | Yes |
| `AssertMetaEqual`, `AssertEqual`, `AssertEqualAs`, `AssertXDRRoundTrip` | Yes | Yes |
| `AssertLedgerEntriesEqual`, `AssertOperationsEqual`, `AssertLedgerKeyEqual` | Yes | Yes |
| `AssertEventEmitted`, `AssertEventCount`, `AssertNoEvents`, `AssertEventsEqual` | Yes | Yes |
| `AssertReturnValue`, `AssertReturnValueWithSpec` | Yes | No* |
| `AssertRefundFeeEqual` | Yes | No* |
| `AssertLedgerCloseMetaProtocol`, `AssertLedgerCloseTime` | N/A | N/A |
| Envelope assertions (`AssertSourceAccount`, `AssertFee`, `AssertMemo`, `AssertOperationTypes`, `AssertSignaturesPresent`, `AssertResourceFee`, `AssertSorobanResources`, `AssertFootprintExact`, `AssertInvokeHostFunctionArgs`, `AssertContractWasmHash`, `AssertTimeBounds`, `AssertContractAuthValid`, ...) | Independent | Independent |
| Result assertions (`AssertSucceeded`, `AssertFailed`, `AssertResultCode`, `AssertOperationResultCode`, `AssertOperationSucceeded`, `AssertConsumedFeeWithin`, `AssertInflationPayouts`, ...) | Independent | Independent |
| Simulation assertions (`AssertSimulationSucceeded`, `AssertSimulatedReturnValue`, `AssertInstructionsBelow`, `AssertSimulationResourcesWithin`) | Independent | Independent |
| Ledger-header assertions (`AssertLedgerHeader`, `AssertFeePool`, `AssertFeePoolChanged`) | Independent | Independent |

### Notes on specific rows

- **Contract-event assertions** (`AssertEventEmitted`, `AssertEventCount`,
  `AssertNoEvents`, `AssertEventsEqual`) read
  `TransactionMetaV3.SorobanMeta.Events` for V3 and collect
  `TransactionMetaV4.Operations[i].Events` in operation order for V4. The
  transaction-level `TransactionMetaV4.Events` stream (fee events, CAP-67
  events, and other staged events) is not part of this operation-event list;
  asserting on that stream is planned below.
- **Return-value assertions** (`AssertReturnValue`,
  `AssertReturnValueWithSpec`) currently read
  `TransactionMetaV3.SorobanMeta.ReturnValue`. Version 4 stores an optional
  `*ScVal` in `SorobanTransactionMetaV2.ReturnValue`; use
  `AssertContractError` for an error return value in V4, and use
  `AssertMetaEqual` or a golden fixture to pin a successful V4 return value
  until the V4 return-value support lands.
- **`AssertRefundFeeEqual`** reads the fee extension from the version 3
  `SorobanTransactionMeta`. Version 4 stores the same fee breakdown in
  `SorobanTransactionMetaV2.Ext`; that path is not read yet.
- `AssertLedgerCloseMetaProtocol` and `AssertLedgerCloseTime` read
  `LedgerCloseMeta`, not `TransactionMeta`. They accept `LedgerCloseMetaV0`,
  `V1`, and `V2` through the SDK's version-independent accessors. There is no
  `TransactionMetaV3`/`V4` column for them.

### Planned Protocol 23 assertions

These are not in the current release. Until they land, tests that need them
should assert on the raw XDR with `focus.AssertEqualAs` / `focus.AssertMetaEqual`
or pin the whole meta with a golden fixture:

- fee-event assertions for the version 4 transaction event stream;
- CAP-67 event assertions for classic operations;
- explicit restoration assertions for `LEDGER_ENTRY_RESTORED` changes;
- automatic-restoration assertions for `archivedSorobanEntries`.

---

## 3. Writing tests that handle both V3 and V4

Do not call `meta.MustV3()` or `meta.MustV4()` directly. Both panic when the
meta is the other version. Use the checked accessors and walk the version that
is present, or let `focus`'s ledger-change assertions do the walking for you.

The following helper works for both versions. It flattens transaction-before,
operation, and transaction-after changes in protocol order:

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

// changedEntries returns every ledger entry change in meta, in protocol order.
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

func TestLiveUntilLedgerSeq(t *testing.T) {
    metaXDR := fixtureXDR(t, "extend_ttl.meta.txt")

    var meta xdr.TransactionMeta
    if err := xdr.SafeUnmarshalBase64(metaXDR, &meta); err != nil {
        t.Fatalf("decoding meta: %v", err)
    }

    const wantLiveUntil xdr.Uint32 = 5_000_000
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
            return
        }
    }
    t.Errorf("liveUntilLedgerSeq %d not found in any TTL ledger change", wantLiveUntil)
}
```

For ledger-entry assertions, pass the meta directly; `focus` already flattens
`V3` and `V4`:

```go
package lifecycle_test

import (
    "testing"

    "github.com/stellar-optics/stellar-focus/pkg/focus"
)

func assertClaimableBalance(t *testing.T, metaXDR, claimant string) {
    focus.AssertClaimableBalanceCreated(t, metaXDR, claimant, 10_0000000)
}
```

For diagnostic events, `focus` reads both versions through
`TransactionMeta.GetDiagnosticEvents`, so `AssertDiagnosticEventEmitted`,
`AssertDiagnosticEventOrder`, `AssertDiagnosticEventTimeline`,
`AssertContractLogMessage`, `AssertContractError`, and
`AssertContractPanicReason` work on V4 without changes.

---

## 4. Re-capturing fixtures and reviewing the diff

A Protocol 23 re-capture changes the decoded tree. That is expected: the
transaction still did the same thing, but its metadata now uses the version 4
layout.

### Capture fresh fixtures

```sh
# One transaction
focus capture tx <tx-hash> --out testdata/ --force

# A batch of hashes, one per line (prefix names are optional)
focus capture tx --batch hashes.txt --out testdata/ --force
```

`focus capture` records the network, ledger, capture time, and transaction hash
as provenance, and writes the envelope, result, and meta as separate fixtures.
Use a separate output directory when you want to compare old V3 and new V4
fixtures side by side.

### Compare fixtures used by Go golden tests

```sh
# Show the decoded field-by-field difference before rewriting
go test ./... -focus.update -output-dir updates/

# Interactively accept or reject each proposed fixture
focus golden resolve --candidate updates/ testdata/
```

`go test ./... -focus.update` rewrites fixtures in place. Review the diff before
committing it. Expect diffs such as:

```text
~ V3.SorobanMeta.Events
+ V4.Operations[0].Events
~ V4.SorobanMeta.ReturnValue
+ null
```

When only the lens formatter improved, re-render the decoded section without
changing the stored XDR:

```sh
focus refresh testdata/
focus golden lint testdata/
```

`focus verify testdata/` re-fetches fixtures from the network and is a live
check, not an offline test. Keep it out of the offline unit-test job.

---

## 5. Keeping historical V3 fixtures valid

Version 3 metadata is still valid XDR and remains readable by the Stellar SDK
and by `focus`. Re-capturing a transaction is what changes its shape; the old
fixture does not stop working when the network upgrades.

To keep a historical test on V3 while new captures are V4:

1. Do not run `-focus.update` on the directory that holds the V3 fixture. Use
   `focus golden resolve` and reject the V3-to-V4 proposal, or keep historical
   fixtures in a separate directory (for example `testdata/v3/`).
2. Keep the recorded V3 `TransactionMeta` XDR. `focus` dispatches on `meta.V`,
   so the same test assertions read `V3` and `V4` fixtures when the assertion
   supports both versions.
3. If you need a V3 fixture without a network capture, build a golden fixture
   from stored V3 XDR:

   ```sh
   focus encode --type TransactionMeta --in meta_v3.xdr \
     --out testdata/v3/meta.golden.json --description "V3 historical meta"
   ```

4. Pin the fixture with `golden.New(t, golden.WithDir("testdata/v3"))` or
   `focus.AssertMetaEqual` so a later capture cannot silently replace it.
5. Do not call `meta.MustV3()` in shared helpers. The `changedEntries` helper
   above reads V3 and V4 without assuming either version is present.

---

## 6. See also

- [Soroban Smart Contract Testing Guide](../soroban_testing_guide.md)
- [State Archival Testing Guide](state_archival_testing.md)
- [Golden Fixtures & CI Integration Guide](../golden_fixtures_guide.md)
- [Offline Fixture Encoding Guide](offline_fixture_encoding.md)
