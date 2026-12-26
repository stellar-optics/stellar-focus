# Ledger Close Meta Cookbook

A `LedgerCloseMeta` is the record a ledger close leaves behind. It holds every
transaction the ledger applied, the upgrades it carried, the keys the protocol
evicted, and — from V1 on — the size of the live Soroban state. A transaction
meta answers questions about one transaction; a ledger close meta answers
questions about the ledger itself.

This cookbook shows how to assert against a captured ledger. Every assertion
accepts the ledger as a `focus.Value`: base64 XDR, raw bytes, an
`xdr.LedgerCloseMeta`, or a decoded `*lens.Value`. That means a fixture can be
passed straight from `golden.Load` without a conversion at the call site.

## Loading a captured ledger

A captured ledger is stored like any other fixture: base64 XDR in the `xdr`
field, with `type` set to `LedgerCloseMeta`.

```go
fixture, err := golden.Load("testdata/ledger_5000000.golden.json")
if err != nil {
	t.Fatal(err)
}
lcm := fixture.XDR
```

The examples below use `lcm` as that base64 string.

## Which arm am I looking at?

`LedgerCloseMeta` has three arms:

| Arm | Transactions | Upgrades | Evicted keys | Live Soroban state size |
| --- | --- | --- | --- | --- |
| V0 | yes | yes | no | no |
| V1 | yes | yes | yes | yes |
| V2 | yes | yes | yes | yes |

An assertion that needs a field the arm does not have reports that the field is
unavailable. It does not treat a missing field as empty, because a check that
silently compared nothing would always pass.

## Evictions

`AssertEvictedKeys` compares the evicted keys as a set, so order and duplicates
do not matter:

```go
focus.AssertEvictedKeys(t, lcm, source, otherAccount)
```

`AssertKeyEvicted` checks one key:

```go
focus.AssertKeyEvicted(t, lcm, source)
```

Passing no keys to `AssertEvictedKeys` asserts that the ledger evicted nothing:

```go
focus.AssertEvictedKeys(t, lcm)
```

## Live Soroban state size

`AssertLiveSorobanStateSize` checks the size in bytes, inclusive:

```go
focus.AssertLiveSorobanStateSize(t, lcm, 1_000_000, 2_000_000)
```

Use a range rather than an exact number where the protocol's bookkeeping can
move a little between captures.

## Transactions in the ledger

`AssertTransactionInLedger` checks that the ledger recorded a transaction. The
hash may be a hex string (with or without a `0x` prefix), an `xdr.Hash` or 32
raw bytes:

```go
focus.AssertTransactionInLedger(t, lcm,
	"2b2e276a4e0e4a4b7c3d2f1e0a9b8c7d6e5f4a3b2c1d0e9f8a7b6c5d4e3f2a1b")
```

`TransactionMetaFromLedger` returns the transaction's apply-phase
`TransactionMeta` as base64 XDR, so it can be handed to any transaction-level
assertion:

```go
meta, err := focus.TransactionMetaFromLedger(lcm, txHash)
if err != nil {
	t.Fatal(err)
}
focus.AssertBalanceChanged(t, meta, source, "native", -100)
```

A transaction the ledger does not record is an error, not an empty value.

## Result meta, fees and refunds

`TxResultMeta` returns the transaction's `TransactionResultMeta` (V0/V1) or
`TransactionResultMetaV1` (V2) as base64 XDR:

```go
resultMeta, err := focus.TxResultMeta(lcm, txHash)
if err != nil {
	t.Fatal(err)
}
```

The result meta carries the fee phases as well as the apply phase. Balance and
ledger-change assertions include them by default, so an exact delta is the XLM
that actually moved:

```go
// 100 stroops of fee plus a 100 stroop payment.
focus.AssertBalanceChanged(t, resultMeta, source, "native", -200)
```

Pass `focus.ExcludeFees()` to count only the operations:

```go
focus.AssertBalanceChanged(t, resultMeta, source, "native", -100, focus.ExcludeFees())
```

`focus.IncludeFees()` exists to be explicit; it is already the default for a
result-meta input. A plain `TransactionMeta` records no fee phase, so the
option has no effect there.

A Soroban refund is processed after the apply phase and is included too:

```go
// Fee of 100, payment of 100, refund of 50.
focus.AssertBalanceChanged(t, resultMeta, source, "native", -150)
```

When a result-meta assertion fails, the listing names the phase of each change,
so a fee and an operation are not confused for one another.

## Upgrades

`AssertUpgradeApplied` checks that the ledger applied an upgrade. The type may
be a name, an `xdr.LedgerUpgradeType`, or an `xdr.LedgerUpgrade` whose type is
checked:

```go
focus.AssertUpgradeApplied(t, lcm, "protocol")
focus.AssertUpgradeApplied(t, lcm, "base_fee")
focus.AssertUpgradeApplied(t, lcm, xdr.LedgerUpgradeTypeLedgerUpgradeMaxSorobanTxSetSize)
```

The names are `protocol`, `base_fee`, `max_tx_set_size`, `base_reserve`,
`flags`, `config` and `max_soroban_tx_set_size`.

## Archived Soroban entries

A Soroban transaction declares archived entries as indices into its read-write
footprint. `AssertArchivedEntries` resolves those indices to the keys they name
and compares them as a set:

```go
focus.AssertArchivedEntries(t, envelope, archivedKey)
```

`AssertNoArchivedEntries` asserts that the transaction declared none:

```go
focus.AssertNoArchivedEntries(t, envelope)
```

Both read through a fee bump to the inner transaction, which is the one that
carries the footprint. An index that is out of range, or that names a read-only
footprint key, is reported as malformed rather than panicking.

`focus.Pretty` includes the declared indices for a Soroban envelope, so a
fixture review shows them without decoding the resource extension by hand.

## Require variants

Every assertion has a `require` mirror that stops the test on failure:

```go
require.EvictedKeys(t, lcm, key)
require.KeyEvicted(t, lcm, key)
require.LiveSorobanStateSize(t, lcm, 1_000_000, 2_000_000)
require.TransactionInLedger(t, lcm, txHash)
require.UpgradeApplied(t, lcm, "protocol")
require.ArchivedEntries(t, envelope, key)
require.NoArchivedEntries(t, envelope)
```

## See also

- [State archival testing](../guides/state_archival_testing.md) for restored
  entries and TTL assertions.
- [Offline fixture encoding](../guides/offline_fixture_encoding.md) for
  turning captured XDR into a fixture.
