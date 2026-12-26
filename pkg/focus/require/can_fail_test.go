package require_test

import (
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focus/require"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// requireCanFailCases calls every require mirror with a known-failing input.
var requireCanFailCases = map[string]func(tb focus.TB){
	"AccountDataDeleted":      func(tb focus.TB) { require.AccountDataDeleted(tb, nil, "") },
	"AccountDataEqual":        func(tb focus.TB) { require.AccountDataEqual(tb, nil, "", nil) },
	"AccountDataEqualFor":     func(tb focus.TB) { require.AccountDataEqualFor(tb, nil, nil, "", nil) },
	"AccountFlags":            func(tb focus.TB) { require.AccountFlags(tb, xdr.Operation{}, 0, 0) },
	"AccountThresholds":       func(tb focus.TB) { require.AccountThresholds(tb, nil, 0, 0, 0, 0) },
	"AuthInvocationTree":      func(tb focus.TB) { require.AuthInvocationTree(tb, nil, "", "") },
	"BalanceChangeRange":      func(tb focus.TB) { require.BalanceChangeRange(tb, nil, nil, nil, 0, 0) },
	"BalanceChanged":          func(tb focus.TB) { require.BalanceChanged(tb, nil, nil, nil, 0) },
	"BalanceForfeited":        func(tb focus.TB) { require.BalanceForfeited(tb, nil, nil, nil, 0) },
	"ChangeTrust":             func(tb focus.TB) { require.ChangeTrust(tb, nil, 0, "", 0) },
	"ClaimPredicateTree":      func(tb focus.TB) { require.ClaimPredicateTree(tb, nil, 0, xdr.ClaimPredicate{}) },
	"ClaimableBalanceCreated": func(tb focus.TB) { require.ClaimableBalanceCreated(tb, nil, nil, 0) },
	"ClaimableBalanceID":      func(tb focus.TB) { require.ClaimableBalanceID(tb, xdr.OperationResult{}, nil) },
	"ClaimableBalanceRevoked": func(tb focus.TB) { require.ClaimableBalanceRevoked(tb, nil, nil) },
	"ClawbackClaimableBalanceMeta": func(tb focus.TB) {
		require.ClawbackClaimableBalanceMeta(tb, xdr.TransactionMeta{}, xdr.ClaimableBalanceId{})
	},
	"ClawbackClaimableBalanceOp": func(tb focus.TB) { require.ClawbackClaimableBalanceOp(tb, nil, 0, nil) },
	"ClawbackOp":                 func(tb focus.TB) { require.ClawbackOp(tb, nil, 0, nil, nil, 0) },
	"ClawbackRevocation":         func(tb focus.TB) { require.ClawbackRevocation(tb, nil, "", "", 0) },
	"ConstructorState":           func(tb focus.TB) { require.ConstructorState(tb, nil, focus.ConstructorState{}) },
	"ConsumedFeeWithin":          func(tb focus.TB) { require.ConsumedFeeWithin(tb, nil, 0) },
	"ContractAuthValid":          func(tb focus.TB) { require.ContractAuthValid(tb, nil, "", focus.ContractCall{}) },
	"ContractDataDurability":     func(tb focus.TB) { require.ContractDataDurability(tb, nil, "", xdr.ScVal{}, 0) },
	"ContractError":              func(tb focus.TB) { require.ContractError(tb, nil, 0, 0) },
	"ContractInstanceOwner":      func(tb focus.TB) { require.ContractInstanceOwner(tb, nil, "", "") },
	"ContractLogMessage":         func(tb focus.TB) { require.ContractLogMessage(tb, nil, "") },
	"ContractOwner":              func(tb focus.TB) { require.ContractOwner(tb, nil, "", "") },
	"ContractPanicReason":        func(tb focus.TB) { require.ContractPanicReason(tb, nil, nil) },
	"ContractTrapped":            func(tb focus.TB) { require.ContractTrapped(tb, nil) },
	"ContractTrappedWith":        func(tb focus.TB) { require.ContractTrappedWith(tb, nil, "") },
	"ContractWasmHash":           func(tb focus.TB) { require.ContractWasmHash(tb, xdr.Operation{}, [32]byte{}) },
	"CreateAccount":              func(tb focus.TB) { require.CreateAccount(tb, nil, 0, "", 0) },
	"DiagnosticEventEmitted":     func(tb focus.TB) { require.DiagnosticEventEmitted(tb, nil, focus.Event{}) },
	"DiagnosticEventOrder":       func(tb focus.TB) { require.DiagnosticEventOrder(tb, nil, nil) },
	"DiagnosticEventTimeline":    func(tb focus.TB) { require.DiagnosticEventTimeline(tb, nil, focus.DiagnosticTimeline{}) },
	"EntryCreated":               func(tb focus.TB) { require.EntryCreated(tb, nil, nil) },
	"EntryDeleted":               func(tb focus.TB) { require.EntryDeleted(tb, nil, nil) },
	"EntryModified":              func(tb focus.TB) { require.EntryModified(tb, nil, nil) },
	"EntrySponsoredBy":           func(tb focus.TB) { require.EntrySponsoredBy(tb, nil, nil, nil) },
	"EnvelopeEqual":              func(tb focus.TB) { require.EnvelopeEqual(tb, nil, nil) },
	"EnvelopeEqualUnordered":     func(tb focus.TB) { require.EnvelopeEqualUnordered(tb, nil, nil) },
	"Equal":                      func(tb focus.TB) { require.Equal(tb, nil, nil) },
	"EqualAs":                    func(tb focus.TB) { require.EqualAs(tb, "", nil, nil) },
	"EventCount":                 func(tb focus.TB) { require.EventCount(tb, nil, 0) },
	"EventEmitted":               func(tb focus.TB) { require.EventEmitted(tb, nil, focus.Event{}) },
	"EventsEqual":                func(tb focus.TB) { require.EventsEqual(tb, nil, nil) },
	"ExtraSigners":               func(tb focus.TB) { require.ExtraSigners(tb, nil) },
	"Failed":                     func(tb focus.TB) { require.Failed(tb, nil) },
	"FailedOperations":           func(tb focus.TB) { require.FailedOperations(tb, nil) },
	"FailureSnapshot":            func(tb focus.TB) { require.FailureSnapshot(tb, "", nil) },
	"Fee":                        func(tb focus.TB) { require.Fee(tb, nil, 0) },
	"FeeBump":                    func(tb focus.TB) { require.FeeBump(tb, nil, false) },
	"FeeBumpInner":               func(tb focus.TB) { require.FeeBumpInner(tb, nil, nil) },
	"FeeBumpInnerResultCode":     func(tb focus.TB) { require.FeeBumpInnerResultCode(tb, nil, "") },
	"FeePool":                    func(tb focus.TB) { require.FeePool(tb, nil, 0) },
	"FeePoolChanged":             func(tb focus.TB) { require.FeePoolChanged(tb, nil, nil, 0) },
	"FootprintContains":          func(tb focus.TB) { require.FootprintContains(tb, nil, nil, nil) },
	"FootprintExact":             func(tb focus.TB) { require.FootprintExact(tb, nil, nil, nil) },
	"HashSigner":                 func(tb focus.TB) { require.HashSigner(tb, nil, [32]byte{}, 0) },
	"InflationPaid":              func(tb focus.TB) { require.InflationPaid(tb, nil, nil, 0) },
	"InflationPayouts":           func(tb focus.TB) { require.InflationPayouts(tb, nil, nil) },
	"InstructionsBelow":          func(tb focus.TB) { require.InstructionsBelow(tb, nil, 0) },
	"InvokeHostFunctionArgs":     func(tb focus.TB) { require.InvokeHostFunctionArgs(tb, xdr.Operation{}, "", "", nil) },
	"LedgerBounds":               func(tb focus.TB) { require.LedgerBounds(tb, nil, 0, 0) },
	"LedgerCloseMetaProtocol":    func(tb focus.TB) { require.LedgerCloseMetaProtocol(tb, xdr.LedgerCloseMeta{}, 0) },
	"LedgerCloseTime":            func(tb focus.TB) { require.LedgerCloseTime(tb, xdr.LedgerCloseMeta{}, 0, 0) },
	"LedgerEntriesEqual":         func(tb focus.TB) { require.LedgerEntriesEqual(tb, nil, nil) },
	"LedgerEntryState":           func(tb focus.TB) { require.LedgerEntryState(tb, nil, nil, focus.EntryStateTransition(0)) },
	"LedgerHeader":               func(tb focus.TB) { require.LedgerHeader(tb, nil, 0, 0, 0) },
	"LedgerKeyEqual":             func(tb focus.TB) { require.LedgerKeyEqual(tb, nil, nil) },
	"LedgerboundsValid":          func(tb focus.TB) { require.LedgerboundsValid(tb, nil, 0, 0) },
	"LiquidityPoolDeposit":       func(tb focus.TB) { require.LiquidityPoolDeposit(tb, nil) },
	"LiquidityPoolShares":        func(tb focus.TB) { require.LiquidityPoolShares(tb, nil, "", 0) },
	"LiquidityPoolWithdraw": func(tb focus.TB) {
		require.LiquidityPoolWithdraw(tb, xdr.Operation{}, xdr.PoolId{}, xdr.Int64(0), xdr.Int64(0), xdr.Int64(0))
	},
	"LiquidityPoolWithdrawal":   func(tb focus.TB) { require.LiquidityPoolWithdrawal(tb, nil, nil, focus.PoolChange{}) },
	"Memo":                      func(tb focus.TB) { require.Memo(tb, nil, "") },
	"MemoHash":                  func(tb focus.TB) { require.MemoHash(tb, nil, [32]byte{}) },
	"MemoHashEqual":             func(tb focus.TB) { require.MemoHashEqual(tb, nil, nil) },
	"MemoID":                    func(tb focus.TB) { require.MemoID(tb, nil, 0) },
	"MemoIDEqual":               func(tb focus.TB) { require.MemoIDEqual(tb, nil, 0) },
	"MemoReturnEqual":           func(tb focus.TB) { require.MemoReturnEqual(tb, nil, nil) },
	"MemoText":                  func(tb focus.TB) { require.MemoText(tb, nil, "") },
	"MemoTextEqual":             func(tb focus.TB) { require.MemoTextEqual(tb, nil, "") },
	"MetaEqual":                 func(tb focus.TB) { require.MetaEqual(tb, nil, nil) },
	"NoEvents":                  func(tb focus.TB) { require.NoEvents(tb, nil) },
	"NoFootprintConflicts":      func(tb focus.TB) { require.NoFootprintConflicts(tb, nil) },
	"NoMemo":                    func(tb focus.TB) { require.NoMemo(tb, nil) },
	"NoTimeBounds":              func(tb focus.TB) { require.NoTimeBounds(tb, nil) },
	"OfferCreated":              func(tb focus.TB) { require.OfferCreated(tb, nil, focus.Offer{}) },
	"OfferPriceRatio":           func(tb focus.TB) { require.OfferPriceRatio(tb, nil, 0, 0) },
	"OperationCount":            func(tb focus.TB) { require.OperationCount(tb, nil, 0) },
	"OperationFailed":           func(tb focus.TB) { require.OperationFailed(tb, nil, 0, "") },
	"OperationResultCode":       func(tb focus.TB) { require.OperationResultCode(tb, nil, 0, "") },
	"OperationSequence":         func(tb focus.TB) { require.OperationSequence(tb, nil, nil) },
	"OperationSourceAccount":    func(tb focus.TB) { require.OperationSourceAccount(tb, nil, 0, "") },
	"OperationSucceeded":        func(tb focus.TB) { require.OperationSucceeded(tb, nil, 0) },
	"OperationType":             func(tb focus.TB) { require.OperationType(tb, nil, 0, "") },
	"OperationTypes":            func(tb focus.TB) { require.OperationTypes(tb, nil) },
	"OperationsEqual":           func(tb focus.TB) { require.OperationsEqual(tb, nil, nil) },
	"OperationsMatch":           func(tb focus.TB) { require.OperationsMatch(tb, nil) },
	"PassiveOffer":              func(tb focus.TB) { require.PassiveOffer(tb, nil, false) },
	"Payment":                   func(tb focus.TB) { require.Payment(tb, nil, 0, "", 0, "") },
	"PreAuthTxSigner":           func(tb focus.TB) { require.PreAuthTxSigner(tb, nil, [32]byte{}, 0) },
	"RefundFeeEqual":            func(tb focus.TB) { require.RefundFeeEqual(tb, nil, 0) },
	"ResourceFee":               func(tb focus.TB) { require.ResourceFee(tb, nil, 0) },
	"ResultCode":                func(tb focus.TB) { require.ResultCode(tb, nil, "") },
	"ResultEqual":               func(tb focus.TB) { require.ResultEqual(tb, nil, nil) },
	"ReturnValue":               func(tb focus.TB) { require.ReturnValue(tb, nil, nil) },
	"ReturnValueWithSpec":       func(tb focus.TB) { require.ReturnValueWithSpec(tb, nil, nil, "", nil) },
	"RevokeAccountSponsorship":  func(tb focus.TB) { require.RevokeAccountSponsorship(tb, xdr.Operation{}, "") },
	"RevokeSignerSponsorship":   func(tb focus.TB) { require.RevokeSignerSponsorship(tb, xdr.Operation{}, "", xdr.SignerKey{}) },
	"RevokeSponsorship":         func(tb focus.TB) { require.RevokeSponsorship(tb, xdr.Operation{}, 0, nil) },
	"Sequence":                  func(tb focus.TB) { require.Sequence(tb, nil, 0) },
	"SequenceAge":               func(tb focus.TB) { require.SequenceAge(tb, nil, 0) },
	"SetTrustLineFlags":         func(tb focus.TB) { require.SetTrustLineFlags(tb, xdr.Operation{}, "", xdr.Asset{}, 0, 0) },
	"SignatureCount":            func(tb focus.TB) { require.SignatureCount(tb, nil, 0) },
	"SignatureHints":            func(tb focus.TB) { require.SignatureHints(tb, nil) },
	"SignatureThreshold":        func(tb focus.TB) { require.SignatureThreshold(tb, nil, 0) },
	"SignaturesPresent":         func(tb focus.TB) { require.SignaturesPresent(tb, nil) },
	"SignedBy":                  func(tb focus.TB) { require.SignedBy(tb, nil) },
	"SignerWeight":              func(tb focus.TB) { require.SignerWeight(tb, nil, "", 0) },
	"SignersEqual":              func(tb focus.TB) { require.SignersEqual(tb, nil, nil, nil) },
	"SimulatedReturnValue":      func(tb focus.TB) { require.SimulatedReturnValue(tb, nil, nil) },
	"SimulationResourcesWithin": func(tb focus.TB) { require.SimulationResourcesWithin(tb, nil, 0, 0) },
	"SimulationSucceeded":       func(tb focus.TB) { require.SimulationSucceeded(tb, nil) },
	"Snapshot":                  func(tb focus.TB) { require.Snapshot(tb, "", "") },
	"SorobanResources":          func(tb focus.TB) { require.SorobanResources(tb, nil, 0, 0, 0) },
	"SourceAccount":             func(tb focus.TB) { require.SourceAccount(tb, nil, "") },
	"SponsorshipTransition":     func(tb focus.TB) { require.SponsorshipTransition(tb, nil, "", "", "") },
	"Succeeded":                 func(tb focus.TB) { require.Succeeded(tb, nil) },
	"ThresholdsEqual":           func(tb focus.TB) { require.ThresholdsEqual(tb, nil, nil, nil) },
	"TimeBounds":                func(tb focus.TB) { require.TimeBounds(tb, nil, 0, 0) },
	"TimeBoundsWindow":          func(tb focus.TB) { require.TimeBoundsWindow(tb, nil, 0) },
	"TimeboundsValid":           func(tb focus.TB) { require.TimeboundsValid(tb, nil, 0, 0) },
	"TradeExecuted":             func(tb focus.TB) { require.TradeExecuted(tb, nil, focus.Trade{}) },
	"TradeVolume":               func(tb focus.TB) { require.TradeVolume(tb, nil, "", "", "", 0, 0) },
	"TrustlineFlags":            func(tb focus.TB) { require.TrustlineFlags(tb, nil, "", "", 0) },
	"TrustlineModified":         func(tb focus.TB) { require.TrustlineModified(tb, nil, nil, nil, 0) },
	"XDRRoundTrip":              func(tb focus.TB) { require.XDRRoundTrip(tb, nil, "") },
}

// TestEveryRequireMirrorCallsFatalf checks that every require wrapper reports
// failure through Fatalf rather than silently returning.
func TestEveryRequireMirrorCallsFatalf(t *testing.T) {
	for name, fn := range requireCanFailCases {
		t.Run(name, func(t *testing.T) {
			tb := focustest.New()
			func() {
				defer func() {
					if r := recover(); r != nil {
						t.Fatalf("%s panicked: %v", name, r)
					}
				}()
				fn(tb)
			}()
			if len(tb.Fatals) == 0 {
				t.Fatalf("%s did not call Fatalf (errors=%v)", name, tb.Errors)
			}
		})
	}
}
