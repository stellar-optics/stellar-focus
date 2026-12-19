package examples_test

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/faketb"
	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

// This file is the runnable companion to
// docs/cookbook/dex_and_liquidity_pools.md. Every test builds its XDR
// offline — no network, no funded accounts — and asserts on classic order
// book offers, claim atoms in a transaction result, and AMM liquidity pool
// reserve/share movements in a transaction meta.

const dexUSDC = "USDC:" + testIssuer

// dexCreditAsset builds a credit asset with the test issuer.
func dexCreditAsset(t *testing.T, code, issuer string) xdr.Asset {
	t.Helper()
	var asset xdr.Asset
	if err := asset.SetCredit(code, mustAccountID(t, issuer)); err != nil {
		t.Fatalf("building credit asset %s: %v", code, err)
	}
	return asset
}

func dexNativeAsset() xdr.Asset {
	return xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}
}

func dexPoolID(seed byte) xdr.PoolId {
	var id xdr.PoolId
	for i := range id {
		id[i] = seed
	}
	return id
}

func dexPoolEntry(id xdr.PoolId, assetA, assetB xdr.Asset, reserveA, reserveB, shares int64) xdr.LedgerEntry {
	return xdr.LedgerEntry{
		LastModifiedLedgerSeq: 42,
		Data: xdr.LedgerEntryData{
			Type: xdr.LedgerEntryTypeLiquidityPool,
			LiquidityPool: &xdr.LiquidityPoolEntry{
				LiquidityPoolId: id,
				Body: xdr.LiquidityPoolEntryBody{
					Type: xdr.LiquidityPoolTypeLiquidityPoolConstantProduct,
					ConstantProduct: &xdr.LiquidityPoolEntryConstantProduct{
						Params: xdr.LiquidityPoolConstantProductParameters{
							AssetA: assetA,
							AssetB: assetB,
							Fee:    30,
						},
						ReserveA:                 xdr.Int64(reserveA),
						ReserveB:                 xdr.Int64(reserveB),
						TotalPoolShares:          xdr.Int64(shares),
						PoolSharesTrustLineCount: 1,
					},
				},
			},
		},
	}
}

func dexOfferEntry(
	t *testing.T, seller string, offerID int64,
	selling, buying xdr.Asset, amount int64, price xdr.Price,
) xdr.LedgerEntry {
	t.Helper()
	return xdr.LedgerEntry{
		LastModifiedLedgerSeq: 42,
		Data: xdr.LedgerEntryData{
			Type: xdr.LedgerEntryTypeOffer,
			Offer: &xdr.OfferEntry{
				SellerId: mustAccountID(t, seller),
				OfferId:  xdr.Int64(offerID),
				Selling:  selling,
				Buying:   buying,
				Amount:   xdr.Int64(amount),
				Price:    price,
			},
		},
	}
}

func dexMeta(ops ...[]xdr.LedgerEntryChange) xdr.TransactionMeta {
	operations := make([]xdr.OperationMeta, 0, len(ops))
	for _, changes := range ops {
		operations = append(operations, xdr.OperationMeta{Changes: changes})
	}
	return xdr.TransactionMeta{
		V:  2,
		V2: &xdr.TransactionMetaV2{Operations: operations},
	}
}

func dexStateChange(entry xdr.LedgerEntry) xdr.LedgerEntryChange {
	return xdr.LedgerEntryChange{Type: xdr.LedgerEntryChangeTypeLedgerEntryState, State: &entry}
}

func dexCreatedChange(entry xdr.LedgerEntry) xdr.LedgerEntryChange {
	return xdr.LedgerEntryChange{Type: xdr.LedgerEntryChangeTypeLedgerEntryCreated, Created: &entry}
}

func dexUpdatedChange(entry xdr.LedgerEntry) xdr.LedgerEntryChange {
	return xdr.LedgerEntryChange{Type: xdr.LedgerEntryChangeTypeLedgerEntryUpdated, Updated: &entry}
}

func dexOrderBookClaim(
	t *testing.T, seller string, offerID int64,
	sold xdr.Asset, amountSold int64, bought xdr.Asset, amountBought int64,
) xdr.ClaimAtom {
	t.Helper()
	return xdr.ClaimAtom{
		Type: xdr.ClaimAtomTypeClaimAtomTypeOrderBook,
		OrderBook: &xdr.ClaimOfferAtom{
			SellerId:     mustAccountID(t, seller),
			OfferId:      xdr.Int64(offerID),
			AssetSold:    sold,
			AmountSold:   xdr.Int64(amountSold),
			AssetBought:  bought,
			AmountBought: xdr.Int64(amountBought),
		},
	}
}

func dexPoolClaim(id xdr.PoolId, sold xdr.Asset, amountSold int64, bought xdr.Asset, amountBought int64) xdr.ClaimAtom {
	return xdr.ClaimAtom{
		Type: xdr.ClaimAtomTypeClaimAtomTypeLiquidityPool,
		LiquidityPool: &xdr.ClaimLiquidityAtom{
			LiquidityPoolId: id,
			AssetSold:       sold,
			AmountSold:      xdr.Int64(amountSold),
			AssetBought:     bought,
			AmountBought:    xdr.Int64(amountBought),
		},
	}
}

func dexManageSellOfferResult(atoms ...xdr.ClaimAtom) xdr.OperationResult {
	return xdr.OperationResult{
		Code: xdr.OperationResultCodeOpInner,
		Tr: &xdr.OperationResultTr{
			Type: xdr.OperationTypeManageSellOffer,
			ManageSellOfferResult: &xdr.ManageSellOfferResult{
				Code: xdr.ManageSellOfferResultCodeManageSellOfferSuccess,
				Success: &xdr.ManageOfferSuccessResult{
					OffersClaimed: atoms,
					Offer: xdr.ManageOfferSuccessResultOffer{
						Effect: xdr.ManageOfferEffectManageOfferDeleted,
					},
				},
			},
		},
	}
}

func dexTradeResult(atoms ...xdr.ClaimAtom) xdr.TransactionResult {
	results := []xdr.OperationResult{dexManageSellOfferResult(atoms...)}
	return xdr.TransactionResult{
		FeeCharged: 100,
		Result: xdr.TransactionResultResult{
			Code:    xdr.TransactionResultCodeTxSuccess,
			Results: &results,
		},
	}
}

// TestDEXOfferCreationAndCancellation covers the three offer operations:
// manage sell, manage buy, and create passive sell. There are no separate
// AssertManageBuyOffer, AssertManageSellOffer or AssertCreatePassiveSellOffer
// helpers in this release; the operation shape is asserted with
// AssertPassiveOffer and AssertOfferPriceRatio, and the resulting ledger
// entry with AssertOfferCreated.
func TestDEXOfferCreationAndCancellation(t *testing.T) {
	t.Parallel()

	usdc := dexCreditAsset(t, "USDC", testIssuer)
	native := dexNativeAsset()

	// Manage sell offer: sell 1000 stroops of USDC for native at 1/2.
	manageSell := xdr.Operation{Body: xdr.OperationBody{
		Type: xdr.OperationTypeManageSellOffer,
		ManageSellOfferOp: &xdr.ManageSellOfferOp{
			Selling: usdc,
			Buying:  native,
			Amount:  1000,
			Price:   xdr.Price{N: 1, D: 2},
			OfferId: 0,
		},
	}}
	focus.AssertPassiveOffer(t, manageSell, false)
	focus.AssertOfferPriceRatio(t, manageSell, 1, 2)

	// Manage buy offer: buy 1000 stroops of USDC with native at 3/4.
	manageBuy := xdr.Operation{Body: xdr.OperationBody{
		Type: xdr.OperationTypeManageBuyOffer,
		ManageBuyOfferOp: &xdr.ManageBuyOfferOp{
			Selling:   usdc,
			Buying:    native,
			BuyAmount: 1000,
			Price:     xdr.Price{N: 3, D: 4},
			OfferId:   0,
		},
	}}
	focus.AssertPassiveOffer(t, manageBuy, false)
	focus.AssertOfferPriceRatio(t, manageBuy, 3, 4)

	// Create passive sell offer: adds liquidity at the same price instead of
	// crossing the spread immediately.
	passive := xdr.Operation{Body: xdr.OperationBody{
		Type: xdr.OperationTypeCreatePassiveSellOffer,
		CreatePassiveSellOfferOp: &xdr.CreatePassiveSellOfferOp{
			Selling: usdc,
			Buying:  native,
			Amount:  1000,
			Price:   xdr.Price{N: 1, D: 2},
		},
	}}
	focus.AssertPassiveOffer(t, passive, true)
	focus.AssertOfferPriceRatio(t, passive, 2, 4) // 2/4 == 1/2

	// After submission the protocol assigns the offer id and stores the
	// remainder in the ledger. AssertOfferCreated reads that OfferEntry.
	offer := dexOfferEntry(t, testSource, 4242, usdc, native, 1000, xdr.Price{N: 1, D: 2})
	meta := dexMeta([]xdr.LedgerEntryChange{dexCreatedChange(offer)})
	focus.AssertOfferCreated(t, meta, focus.Offer{
		Seller:  testSource,
		OfferID: 4242,
		Selling: dexUSDC,
		Buying:  "native",
		Amount:  1000,
		Price:   "1/2",
	})

	// Cancellation is a ManageSellOffer with Amount 0 and the existing offer
	// id. The ledger change is a removal, not a created offer; assert the
	// operation itself and check the envelope carries it.
	cancel := xdr.Operation{Body: xdr.OperationBody{
		Type: xdr.OperationTypeManageSellOffer,
		ManageSellOfferOp: &xdr.ManageSellOfferOp{
			Selling: usdc,
			Buying:  native,
			Amount:  0,
			Price:   xdr.Price{N: 1, D: 2},
			OfferId: 4242,
		},
	}}
	env := xdr.TransactionEnvelope{
		Type: xdr.EnvelopeTypeEnvelopeTypeTx,
		V1: &xdr.TransactionV1Envelope{
			Tx: xdr.Transaction{
				SourceAccount: xdr.MustMuxedAddress(testSource),
				Fee:           100,
				SeqNum:        1,
				Cond:          xdr.Preconditions{Type: xdr.PreconditionTypePrecondNone},
				Memo:          xdr.Memo{Type: xdr.MemoTypeMemoNone},
				Operations:    []xdr.Operation{cancel},
			},
		},
	}
	focus.AssertOperationTypes(t, env, "manage_sell_offer")
}

// TestDEXTradeExecutedWithClaimAtoms checks a classic order book match from
// the transaction result. Amounts and assets are from the matched offer's
// point of view: Sold is what the seller's offer gave up, Bought is what it
// received.
func TestDEXTradeExecutedWithClaimAtoms(t *testing.T) {
	t.Parallel()

	usdc := dexCreditAsset(t, "USDC", testIssuer)
	native := dexNativeAsset()

	// The taker filled offer #99, which sold 1000 USDC and bought 500 XLM.
	atom := dexOrderBookClaim(t, testDest, 99, usdc, 1000, native, 500)
	result := dexTradeResult(atom)

	focus.AssertTradeExecuted(t, result, focus.Trade{
		Seller:       testDest,
		OfferID:      99,
		Sold:         dexUSDC,
		Bought:       "native",
		AmountSold:   1000,
		AmountBought: 500,
	})

	// AssertTradeVolume totals every claim atom for one seller across the
	// transaction. It needs a result, because a meta does not record what
	// the matched offer was paid.
	focus.AssertTradeVolume(t, result, testDest, dexUSDC, "native", 1000, 500)

	// A result that did not match anything reports no trade. Use a faketb
	// here to show the diagnostic without failing the test.
	tb := faketb.New()
	if focus.AssertTradeExecuted(tb, dexTradeResult(), focus.Trade{Seller: testDest}) {
		t.Fatal("AssertTradeExecuted passed for a result with no claim atoms")
	}
	if !strings.Contains(tb.Output(), "records no trade") {
		t.Errorf("unexpected failure message:\n%s", tb.Output())
	}
}

// TestDEXLiquidityPoolDepositSharesAndWithdrawal covers AMM reserve shifts
// and LP share minting/burning. A deposit moves both reserves up and mints
// shares; a withdrawal moves them down and burns shares. A swap moves
// reserves without minting shares.
func TestDEXLiquidityPoolDepositSharesAndWithdrawal(t *testing.T) {
	t.Parallel()

	poolID := dexPoolID(0x7a)
	usdc := dexCreditAsset(t, "USDC", testIssuer)
	native := dexNativeAsset()

	before := dexPoolEntry(poolID, native, usdc, 1000, 2000, 700)
	after := dexPoolEntry(poolID, native, usdc, 1100, 2200, 770)

	depositMeta := dexMeta([]xdr.LedgerEntryChange{
		dexStateChange(before),
		dexUpdatedChange(after),
	})

	// Magnitudes, not signed deltas: the assertion name gives the direction.
	focus.AssertLiquidityPoolDeposit(t, depositMeta, poolID, focus.PoolChange{
		ReserveA: 100,
		ReserveB: 200,
		Shares:   70,
	})
	focus.AssertLiquidityPoolShares(t, depositMeta, strings.Repeat("7a", 32), 70)

	withdrawMeta := dexMeta([]xdr.LedgerEntryChange{
		dexStateChange(after),
		dexUpdatedChange(before),
	})
	focus.AssertLiquidityPoolWithdrawal(t, withdrawMeta, poolID, focus.PoolChange{
		ReserveA: 100,
		ReserveB: 200,
		Shares:   70,
	})
	focus.AssertLiquidityPoolShares(t, withdrawMeta, strings.Repeat("7a", 32), -70)

	// The operation as submitted names the shares to burn and the minimum
	// amounts accepted; AssertLiquidityPoolWithdraw reads the envelope side.
	withdrawOp := xdr.Operation{Body: xdr.OperationBody{
		Type: xdr.OperationTypeLiquidityPoolWithdraw,
		LiquidityPoolWithdrawOp: &xdr.LiquidityPoolWithdrawOp{
			LiquidityPoolId: poolID,
			Amount:          70,
			MinAmountA:      100,
			MinAmountB:      200,
		},
	}}
	focus.AssertLiquidityPoolWithdraw(t, withdrawOp, poolID, 70, 100, 200)
}

// TestDEXLiquidityPoolSwapTrade shows a swap routed through an AMM pool. The
// claim atom is the evidence: it names the pool and both sides of the match.
// The pool's reserve move alone is not enough to distinguish a swap from a
// deposit; shares are the direction signal.
func TestDEXLiquidityPoolSwapTrade(t *testing.T) {
	t.Parallel()

	poolID := dexPoolID(0x7a)
	usdc := dexCreditAsset(t, "USDC", testIssuer)
	native := dexNativeAsset()

	result := dexTradeResult(dexPoolClaim(poolID, usdc, 300, native, 150))
	focus.AssertTradeExecuted(t, result, focus.Trade{
		Pool:         poolID,
		Sold:         dexUSDC,
		Bought:       "native",
		AmountSold:   300,
		AmountBought: 150,
	})
}
