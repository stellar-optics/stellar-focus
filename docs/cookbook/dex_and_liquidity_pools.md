# Testing DEX offers, trades and liquidity pools

Stellar has two execution paths for an asset exchange:

- **Classic order book (DEX).** A `ManageSellOffer`, `ManageBuyOffer` or
  `CreatePassiveSellOffer` operation places an offer. If it crosses an
  existing offer, the protocol matches immediately and records a `ClaimAtom`
  in the transaction result. Any remainder becomes an `OfferEntry` in the
  ledger meta.
- **Liquidity pools (AMM).** A `LiquidityPoolDeposit` or
  `LiquidityPoolWithdraw` operation adds or removes reserves and mints or
  burns pool shares. A path payment or offer that routes through a pool
  produces a `ClaimAtom` of type `ClaimAtomTypeLiquidityPool`.

The runnable companion to this cookbook is
[`examples/dex_test.go`](../../examples/dex_test.go). Run it with:

```sh
go test ./examples/ -run TestDEX -count=1 -v
```

The assertions live in [`pkg/focus/dex_offers.go`](../../pkg/focus/dex_offers.go),
[`pkg/focus/liquidity_pool.go`](../../pkg/focus/liquidity_pool.go) and
[`pkg/focus/path_payment.go`](../../pkg/focus/path_payment.go).

## Which assertion answers which question

| Question | Assertion | Input |
| --- | --- | --- |
| Did an offer remain on the book? | `AssertOfferCreated` | `TransactionMeta` |
| Was the offer operation passive? | `AssertPassiveOffer` | Operation, OfferEntry, LedgerEntry, envelope |
| What price ratio was submitted? | `AssertOfferPriceRatio` | Operation, OfferEntry, LedgerEntry, envelope |
| Did a trade match? | `AssertTradeExecuted` | `TransactionResult` (preferred) or `TransactionMeta` |
| How much did one seller settle in total? | `AssertTradeVolume` | `TransactionResult` |
| Did a deposit/withdrawal move reserves and shares? | `AssertLiquidityPoolDeposit` / `AssertLiquidityPoolWithdrawal` | `TransactionMeta` |
| What was the net share delta? | `AssertLiquidityPoolShares` | `TransactionMeta` |
| What does a withdrawal operation request? | `AssertLiquidityPoolWithdraw` | `xdr.Operation` |
| What does a strict-send path payment operation request? | `AssertPathPaymentStrictSend` | envelope |
| What does a strict-receive path payment operation request? | `AssertPathPaymentStrictReceive` | envelope |
| How much did a strict-send path payment actually deliver? | `AssertPathPaymentStrictSendResult` | `TransactionResult` |
| How much did a strict-receive path payment actually send? | `AssertPathPaymentStrictReceiveResult` | `TransactionResult` |

> **Naming note.** This release does not export helpers named
> `AssertManageBuyOffer`, `AssertManageSellOffer` or
> `AssertCreatePassiveSellOffer`. Their functionality is split across the
> assertions in the table above: the operation side is covered by
> `AssertPassiveOffer` and `AssertOfferPriceRatio` (and the envelope by
> `AssertOperationTypes`), and the ledger side by `AssertOfferCreated`.
> The same applies to a swap assertion: `AssertTradeExecuted` covers both
> order-book and pool claim atoms.

## DEX order creation and cancellation

### Three offer operations, one ledger result

All three offer operations can leave an `OfferEntry` in the ledger. The
difference is in how the operation is interpreted:

| Operation | Direction | Passive? |
| --- | --- | --- |
| `ManageSellOffer` | sell `Selling` asset for `Buying` asset | `false` |
| `ManageBuyOffer` | buy `Buying` asset with `Selling` asset | `false` |
| `CreatePassiveSellOffer` | sell `Selling` asset for `Buying` asset; does not cross the spread | `true` |

Assert the operation shape with `AssertPassiveOffer` and
`AssertOfferPriceRatio`:

```go
focus.AssertPassiveOffer(t, manageSellOp, false)
focus.AssertOfferPriceRatio(t, manageSellOp, 1, 2)

focus.AssertPassiveOffer(t, manageBuyOp, false)
focus.AssertOfferPriceRatio(t, manageBuyOp, 3, 4)

focus.AssertPassiveOffer(t, passiveSellOp, true)
focus.AssertOfferPriceRatio(t, passiveSellOp, 2, 4) // 2/4 == 1/2
```

`AssertOfferPriceRatio` compares prices with exact cross-multiplication
(`N1*D2 == N2*D1`), so an unreduced fraction matches the reduced one and
`2/4` equals `1/2`. A zero or negative denominator is reported as an input
error, not as a mismatch.

### Price as a rational number

The protocol stores a price as `xdr.Price{N, D}`, a signed 32-bit numerator
and denominator: units of the bought asset per unit of the sold asset. In
assertions a price can be given as:

- the string `"N/D"` (for `focus.Offer.Price`), for example `"1/2"` or
  `"2/4"`;
- an `xdr.Price` value;
- `(numerator, denominator)` integers for `AssertOfferPriceRatio`.

Prices are compared as ratios, never as floating-point numbers. Keep
denominators positive; `0/1` is free, `1/0` is rejected as invalid input.

### What reaches the ledger

An offer that crosses the spread is filled on submission. What reaches the
ledger is the remainder — or nothing at all when the offer is completely
filled. Assert the ledger entry with `AssertOfferCreated`:

```go
focus.AssertOfferCreated(t, meta, focus.Offer{
    Seller:  testSource,
    OfferID: 4242,
    Selling: dexUSDC,
    Buying:  "native",
    Amount:  1000,  // stroops remaining on the book
    Price:   "1/2",
})
```

A zero field in `focus.Offer` is not checked. `Seller` accepts a strkey,
`xdr.AccountId` or `xdr.MuxedAccount`. `Selling` and `Buying` accept the
asset forms `AssertBalanceChanged` accepts (`"native"`, `"CODE:ISSUER"`,
`xdr.Asset`, etc.). `Amount` is the amount left, in stroops, not the amount
submitted.

An offer that was completely filled creates no `OfferEntry`, so
`AssertOfferCreated` fails and names `AssertTradeExecuted` as the assertion
for that case. A restored offer entry counts as created.

### Cancellation lifecycle

Cancellation is a `ManageSellOffer` or `ManageBuyOffer` for an existing offer
with `Amount` (or `BuyAmount`) set to zero and the existing `OfferId`. The
ledger change is a **removal** of the offer entry, not a creation.

```text
place offer ──► OfferEntry created (id assigned by protocol)
                       │
          ┌────────────┴────────────┐
          ▼                         ▼
   partial/full match        cancel (Amount = 0)
          │                         │
  result ClaimAtom        OfferEntry removed
  remainder OfferEntry
```

There is no separate `AssertOfferRemoved` helper; assert the operation with
`AssertOperationTypes(t, env, "manage_sell_offer")` and, when the removal
matters, check the meta for the removed entry or pair it with a balance
assertion.

## Trade claim atoms

A transaction result is the protocol's own record of each match. Every
operation that can match records `ClaimAtom`s:

- `ManageSellOffer`
- `ManageBuyOffer`
- `CreatePassiveSellOffer`
- `PathPaymentStrictReceive`
- `PathPaymentStrictSend`

Three claim atom arms exist:

| Arm | Names | Carries |
| --- | --- | --- |
| `ClaimAtomTypeV0` | pre-Protocol 11 raw Ed25519 key | seller, offer id, assets, both amounts |
| `ClaimAtomTypeOrderBook` | order book offer | seller, offer id, assets, both amounts |
| `ClaimAtomTypeLiquidityPool` | AMM pool | pool id, assets, both amounts (no seller) |

`AssertTradeExecuted` accepts a `TransactionResult` or a `TransactionMeta`:

```go
atom := dexOrderBookClaim(t, testDest, 99, usdc, 1000, native, 500)
result := dexTradeResult(atom)

focus.AssertTradeExecuted(t, result, focus.Trade{
    Seller:       testDest,
    OfferID:      99,
    Sold:         dexUSDC,     // what the matched offer gave up
    Bought:       "native",    // what it received
    AmountSold:   1000,
    AmountBought: 500,
})
```

**Direction matters.** `Sold` and `Bought` are from the matched offer's or
pool's point of view, the way the protocol records the claim atom. For the
account that submitted the taker transaction, the two are reversed. Getting
this backwards is the easiest mistake to make here.

Prefer the result over the meta:

- A **result** answers every field, including `AmountBought`, and includes
  trades against liquidity pools.
- A **meta** shows only which offer entries changed. It can establish
  `AmountSold` as the difference between the offer's before and after state,
  but it cannot tell what the offer was paid. Asking for `AmountBought`
  against a meta fails with a message naming the result as the right input.
  A meta also cannot distinguish a matched offer from an owner reducing
  their own offer.

To total one seller's fills across a transaction, use `AssertTradeVolume`:

```go
focus.AssertTradeVolume(t, result, testDest, dexUSDC, "native", 1000, 500)
```

It sums every claim atom for that seller and asset pair across all
successful operations and compares the exact totals. It requires a result,
because a meta cannot establish a settled volume.

## Liquidity pool swaps and share deltas

### Reserves vs shares

A constant-product pool holds two reserves and a total share count. The
direction of a change is told by **shares**:

```text
Deposit:   reserves     ▲    shares ▲   (shares minted)
Withdraw:  reserves     ▼    shares ▼   (shares burned)
Swap:      reserve A    ▲    shares —
           reserve B    ▼
```

A reserve movement with **no** share movement is a swap, not a deposit.
`AssertLiquidityPoolDeposit` and `AssertLiquidityPoolWithdrawal` report a
direction mismatch by naming the other assertion, and
`AssertLiquidityPoolShares` reports the share delta with both reserve
movements shown for context.

### Deposits and withdrawals in the meta

A deposit operation names maximum amounts; the protocol chooses the actual
amounts from the pool's reserves at execution. The amounts a test can pin
down exist only as the before/after difference in the meta:

```go
focus.AssertLiquidityPoolDeposit(t, depositMeta, poolID, focus.PoolChange{
    ReserveA: 100,
    ReserveB: 200,
    Shares:   70,
})
focus.AssertLiquidityPoolShares(t, depositMeta, strings.Repeat("7a", 32), 70)
```

`PoolChange` fields are **magnitudes**, not signed deltas. The assertion name
gives the direction: a deposit adds reserves and mints shares, a withdrawal
removes them and burns shares. A negative field is an input error. All three
fields are checked — leaving one out is usually a test that has not noticed
the protocol chose different amounts than the operation requested.

Creating a pool with its first deposit counts as a deposit: the entry is new,
so its reserves and shares are the movement. Emptying the pool with a final
withdrawal deletes the entry, which counts as a withdrawal of all its shares
and reserves.

Pool identifiers are accepted as 64 hex characters (with or without
`pool:` or `0x`), an `xdr.PoolId`, an `xdr.TrustLineAsset` for the pool's
shares, a `LedgerKey`, or a `LedgerEntry`.

### Swaps through a pool

A swap has no share movement, so its evidence is the claim atom in the
transaction result. `focus.Trade.Pool` names the pool and the amounts are
from the pool's side:

```go
result := dexTradeResult(dexPoolClaim(poolID, usdc, 300, native, 150))
focus.AssertTradeExecuted(t, result, focus.Trade{
    Pool:         poolID,
    Sold:         dexUSDC,
    Bought:       "native",
    AmountSold:   300,
    AmountBought: 150,
})
```

For the pool entry's reserve shift during a swap, read the meta directly or
compare the updated pool entry with `AssertEqualAs`; the dedicated pool change
assertions are for deposits and withdrawals, where the share delta tells the
direction. A swap's reserve delta is the mirror of what the taker received
and paid after fees, so assert the taker side from the result where possible.

### Withdraw operation submission

To assert the operation as submitted rather than the protocol's payout:

```go
focus.AssertLiquidityPoolWithdraw(t, withdrawOp, poolID,
    70,   // shares to burn
    100,  // minimum reserve A accepted
    200,  // minimum reserve B accepted
)
```

Pair it with `AssertLiquidityPoolWithdrawal` or
`AssertLiquidityPoolShares` when the test must prove what the protocol
actually paid out.

## Path payments

A path payment is a DEX trade wrapped in a payment: it crosses the order
book and liquidity pools along an asset path the same way `ManageSellOffer`
does, but the caller pins one side of the trade (how much is sent, or how
much is received) instead of placing a standing offer.

- `PathPaymentStrictSend` pins the send amount; the destination gets at
  least a minimum.
- `PathPaymentStrictReceive` pins the destination amount; the sender risks
  at most a maximum.

Check the operation as submitted with `AssertPathPaymentStrictSend` /
`AssertPathPaymentStrictReceive`:

```go
focus.AssertPathPaymentStrictSend(t, env, 0,
    "USDC:"+issuer, 100_0000000, // send exactly 100 USDC
    destAddress,
    "native", 95_0000000, // deliver at least 95 XLM
    []string{"BTC:"+issuer}, // routed through BTC
)

focus.AssertPathPaymentStrictReceive(t, env, 0,
    "native", 105_0000000, // send at most 105 XLM
    destAddress,
    "USDC:"+issuer, 100_0000000, // deliver exactly 100 USDC
    nil, // direct payment, no intermediate asset
)
```

Pair either with the matching result assertion to check what the protocol
actually settled — the amount strict-send actually delivered, or the amount
strict-receive actually took from the sender — reading the claimed trades
through the same `ClaimAtom` offers a `ManageSellOffer` leaves, via each
result's `Last` field:

```go
focus.AssertPathPaymentStrictSendResult(t, result, 0, 96_2000000)
focus.AssertPathPaymentStrictReceiveResult(t, result, 0, 103_8000000)
```

A failed path payment is not special-cased: check it the same way as any
other operation, with `AssertOperationFailed(t, result, 0,
"path_payment_strict_send_too_few_offers")` or `AssertResultCode`. Pair with
`AssertTradeExecuted` from this cookbook to inspect the offers a path
payment crossed along the way.

## Failure messages to expect

The assertions print the field that differs and the surrounding state:

- `AssertOfferCreated` with one created offer names every differing field
  (`seller`, `offer id`, `selling`, `buying`, `amount`, `price`) and then
  lists the offer that was created. With several created offers it lists all
  of them.
- `AssertTradeExecuted` lists every trade the result or meta recorded, naming
  the counterparty, offer id, operation index, and both amounts (or saying
  the bought amount is not recorded in a meta).
- `AssertLiquidityPoolDeposit` / `AssertLiquidityPoolWithdrawal` name each
  reserve and share mismatch with both stroops and XLM-style decimal units,
  then show the pool's before → after state.
- `AssertLiquidityPoolShares` reports the share delta mismatch and shows the
  reserve movements underneath it.

## Related documentation

- [Runnable DEX examples](../../examples/dex_test.go)
- [Claimable balances cookbook](claimable_balances.md) — the ledger-change
  assertions and metadata patterns used here.
- [Multi-operation pipelines cookbook](multi_operation_pipelines.md) — ordered
  operation assertions for transactions combining offer and payment steps.
- [Architecture](../architecture.md) — why offer and trade assertions read
  the meta and result separately.
