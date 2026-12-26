// Package require mirrors the assertions in pkg/focus with Fatalf semantics.
//
// focus assertions report through Errorf and let the test continue, which is
// what you want in a table test that should report every problem in one run.
// These stop the test at the first failure, which is what you want when
// everything after the assertion would be meaningless — a decode that failed,
// or a nil result there is no point inspecting further.
//
// The split, and the naming, follow the convention Go developers already know
// from testify's assert and require packages.
package require

import (
	"fmt"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/simulate"
)

// fatalTB adapts a focus.TB so reported failures become fatal.
//
// Errorf is routed to Fatalf, so the underlying testing.T stops the test.
// Everything else passes straight through.
type fatalTB struct {
	focus.TB
}

// Errorf routes to Fatalf on the embedded TB. This is not recursive: only
// Errorf is overridden here, so Helper and Fatalf resolve to the wrapped
// implementation.
func (f fatalTB) Errorf(format string, args ...any) {
	f.Helper()
	f.Fatalf(format, args...)
}

func fatal(t focus.TB) focus.TB {
	return fatalTB{TB: t}
}

// groupTB records the failures a Group's closure reports instead of passing
// them straight to the test, so every assertion in the group can run before
// the test is stopped.
type groupTB struct {
	focus.TB
	messages []string
}

// Errorf records a failure rather than reporting it immediately.
func (g *groupTB) Errorf(format string, args ...any) {
	g.messages = append(g.messages, fmt.Sprintf(format, args...))
}

// Fatalf records a failure as well. A fatal assertion inside a group cannot
// stop the test without hiding the rest of the group, which is the problem
// Group exists to solve, so it is reported with the other failures at the
// end.
func (g *groupTB) Fatalf(format string, args ...any) {
	g.Errorf(format, args...)
}

// Group runs several focus assertions as one fatal check.
//
// The assertions are given a recording focus.TB, so a mismatch in any of them
// does not stop the closure: every assertion runs and every failure is
// collected. If anything failed, the collected messages are reported through
// Errorf and the test is then stopped with Fatalf, so downstream logic never
// runs on a value that failed its prerequisites.
//
//	require.Group(t, func(g focus.TB) {
//		focus.AssertFee(g, env, 100)
//		focus.AssertSourceAccount(g, env, alice)
//		focus.AssertOperationCount(g, env, 2)
//	})
//
// A group that passes reports nothing.
func Group(t focus.TB, fn func(g focus.TB)) {
	t.Helper()
	if fn == nil {
		t.Fatalf("group assertions failed: no assertions were given")
		return
	}

	recorder := &groupTB{TB: t}
	fn(recorder)

	if len(recorder.messages) == 0 {
		return
	}
	for _, msg := range recorder.messages {
		t.Errorf("%s", msg)
	}
	t.Fatalf("group assertions failed")
}

// EnvelopeEqual is focus.AssertEnvelopeEqual, stopping the test on failure.
func EnvelopeEqual(t focus.TB, want, got focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertEnvelopeEqual(fatal(t), want, got, opts...)
}

// EnvelopeEqualUnordered is focus.AssertEnvelopeEqualUnordered, stopping the
// test on failure.
func EnvelopeEqualUnordered(t focus.TB, want, got focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertEnvelopeEqualUnordered(fatal(t), want, got, opts...)
}

// ResultEqual is focus.AssertResultEqual, stopping the test on failure.
func ResultEqual(t focus.TB, want, got focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertResultEqual(fatal(t), want, got, opts...)
}

// MetaEqual is focus.AssertMetaEqual, stopping the test on failure.
func MetaEqual(t focus.TB, want, got focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertMetaEqual(fatal(t), want, got, opts...)
}

// Equal is focus.AssertEqual, stopping the test on failure.
func Equal(t focus.TB, want, got focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertEqual(fatal(t), want, got, opts...)
}

// LedgerEntriesEqual is focus.AssertLedgerEntriesEqual, stopping the test on failure.
func LedgerEntriesEqual(t focus.TB, want, got focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertLedgerEntriesEqual(fatal(t), want, got, opts...)
}

// OperationsEqual is focus.AssertOperationsEqual, stopping the test on failure.
func OperationsEqual(t focus.TB, want, got focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertOperationsEqual(fatal(t), want, got, opts...)
}

// NoFootprintConflicts is focus.AssertNoFootprintConflicts, stopping the test on failure.
func NoFootprintConflicts(t focus.TB, txs focus.Value) {
	t.Helper()
	focus.AssertNoFootprintConflicts(fatal(t), txs)
}

// EqualAs is focus.AssertEqualAs, stopping the test on failure.
func EqualAs(t focus.TB, typeName string, want, got focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertEqualAs(fatal(t), typeName, want, got, opts...)
}

// XDRRoundTrip is focus.AssertXDRRoundTrip, stopping the test on failure.
func XDRRoundTrip(t focus.TB, value focus.Value, typeName string) {
	t.Helper()
	focus.AssertXDRRoundTrip(fatal(t), value, typeName)
}

// SourceAccount is focus.AssertSourceAccount, stopping the test on failure.
func SourceAccount(t focus.TB, envelope focus.Value, want string, opts ...focus.Option) {
	t.Helper()
	focus.AssertSourceAccount(fatal(t), envelope, want, opts...)
}

// FeeSourceAccount is focus.AssertFeeSourceAccount, stopping the test on
// failure.
func FeeSourceAccount(t focus.TB, envelope focus.Value, want string, opts ...focus.Option) {
	t.Helper()
	focus.AssertFeeSourceAccount(fatal(t), envelope, want, opts...)
}

// FeeBumpFee is focus.AssertFeeBumpFee, stopping the test on failure.
func FeeBumpFee(t focus.TB, envelope focus.Value, want int64) {
	t.Helper()
	focus.AssertFeeBumpFee(fatal(t), envelope, want)
}

// Fee is focus.AssertFee, stopping the test on failure.
func Fee(t focus.TB, envelope focus.Value, want int64) {
	t.Helper()
	focus.AssertFee(fatal(t), envelope, want)
}

// Sequence is focus.AssertSequence, stopping the test on failure.
func Sequence(t focus.TB, envelope focus.Value, want int64, opts ...focus.Option) {
	t.Helper()
	focus.AssertSequence(fatal(t), envelope, want, opts...)
}

// TimeboundsValid is focus.AssertTimeboundsValid, stopping the test on
// failure.
func TimeboundsValid(t focus.TB, envelope focus.Value, minTime, maxTime int64) {
	t.Helper()
	focus.AssertTimeboundsValid(fatal(t), envelope, minTime, maxTime)
}

// TimeBounds is focus.AssertTimeBounds, stopping the test on failure.
func TimeBounds(t focus.TB, envelope focus.Value, wantMinTime, wantMaxTime int64) {
	t.Helper()
	focus.AssertTimeBounds(fatal(t), envelope, wantMinTime, wantMaxTime)
}

// TimeBoundsWindow is focus.AssertTimeBoundsWindow, stopping the test on
// failure.
func TimeBoundsWindow(t focus.TB, envelope focus.Value, wantDuration time.Duration) {
	t.Helper()
	focus.AssertTimeBoundsWindow(fatal(t), envelope, wantDuration)
}

// NoTimeBounds is focus.AssertNoTimeBounds, stopping the test on failure.
func NoTimeBounds(t focus.TB, envelope focus.Value) {
	t.Helper()
	focus.AssertNoTimeBounds(fatal(t), envelope)
}

// ExtraSigners is focus.AssertExtraSigners, stopping the test on failure.
func ExtraSigners(t focus.TB, envelope focus.Value, wantSigners ...string) {
	t.Helper()
	focus.AssertExtraSigners(fatal(t), envelope, wantSigners...)
}

// SequenceAge is focus.AssertSequenceAge, stopping the test on failure.
func SequenceAge(t focus.TB, envelope focus.Value, wantMinAge time.Duration, opts ...focus.Option) {
	t.Helper()
	focus.AssertSequenceAge(fatal(t), envelope, wantMinAge, opts...)
}

// AuthInvocationTree is focus.AssertAuthInvocationTree, stopping the test on failure.
func AuthInvocationTree(t focus.TB, xdrInput focus.Value, rootContract string, rootFunction string, subInvocations ...focus.ExpectedInvocation) {
	t.Helper()
	focus.AssertAuthInvocationTree(fatal(t), xdrInput, rootContract, rootFunction, subInvocations...)
}

// LedgerboundsValid is focus.AssertLedgerboundsValid, stopping the test on
// failure.
func LedgerboundsValid(t focus.TB, envelope focus.Value, minLedger, maxLedger uint32) {
	t.Helper()
	focus.AssertLedgerboundsValid(fatal(t), envelope, minLedger, maxLedger)
}

// LedgerBounds is focus.AssertLedgerBounds, stopping the test on failure.
func LedgerBounds(t focus.TB, envelope focus.Value, wantMinLedger, wantMaxLedger uint32) {
	t.Helper()
	focus.AssertLedgerBounds(fatal(t), envelope, wantMinLedger, wantMaxLedger)
}

// Memo is focus.AssertMemo, stopping the test on failure.
func Memo(t focus.TB, envelope focus.Value, want string, opts ...focus.Option) {
	t.Helper()
	focus.AssertMemo(fatal(t), envelope, want, opts...)
}

// MemoTextEqual is focus.AssertMemoTextEqual, stopping the test on failure.
func MemoTextEqual(t focus.TB, envelope focus.Value, want string, opts ...focus.Option) {
	t.Helper()
	focus.AssertMemoTextEqual(fatal(t), envelope, want, opts...)
}

// MemoIDEqual is focus.AssertMemoIDEqual, stopping the test on failure.
func MemoIDEqual(t focus.TB, envelope focus.Value, want uint64, opts ...focus.Option) {
	t.Helper()
	focus.AssertMemoIDEqual(fatal(t), envelope, want, opts...)
}

// MemoHashEqual is focus.AssertMemoHashEqual, stopping the test on failure.
func MemoHashEqual(t focus.TB, envelope focus.Value, want focus.Value) {
	t.Helper()
	focus.AssertMemoHashEqual(fatal(t), envelope, want)
}

// MemoReturnEqual is focus.AssertMemoReturnEqual, stopping the test on
// failure.
func MemoReturnEqual(t focus.TB, envelope focus.Value, want focus.Value) {
	t.Helper()
	focus.AssertMemoReturnEqual(fatal(t), envelope, want)
}

// MemoText is focus.AssertMemoText, stopping the test on failure.
func MemoText(t focus.TB, envelope focus.Value, want string, opts ...focus.Option) {
	t.Helper()
	focus.AssertMemoText(fatal(t), envelope, want, opts...)
}

// MemoID is focus.AssertMemoID, stopping the test on failure.
func MemoID(t focus.TB, envelope focus.Value, want uint64, opts ...focus.Option) {
	t.Helper()
	focus.AssertMemoID(fatal(t), envelope, want, opts...)
}

// MemoHash is focus.AssertMemoHash, stopping the test on failure.
func MemoHash(t focus.TB, envelope focus.Value, want [32]byte) {
	t.Helper()
	focus.AssertMemoHash(fatal(t), envelope, want)
}

// NoMemo is focus.AssertNoMemo, stopping the test on failure.
func NoMemo(t focus.TB, envelope focus.Value) {
	t.Helper()
	focus.AssertNoMemo(fatal(t), envelope)
}

// OperationSourceAccount is focus.AssertOperationSourceAccount, stopping the
// test on failure.
func OperationSourceAccount(t focus.TB, envelope focus.Value, opIndex int, want string, opts ...focus.Option) {
	t.Helper()
	focus.AssertOperationSourceAccount(fatal(t), envelope, opIndex, want, opts...)
}

// OperationCount is focus.AssertOperationCount, stopping the test on failure.
func OperationCount(t focus.TB, envelope focus.Value, want int) {
	t.Helper()
	focus.AssertOperationCount(fatal(t), envelope, want)
}

// OperationTypes is focus.AssertOperationTypes, stopping the test on failure.
func OperationTypes(t focus.TB, envelope focus.Value, want ...string) {
	t.Helper()
	focus.AssertOperationTypes(fatal(t), envelope, want...)
}

// OperationSequence is focus.AssertOperationSequence, stopping the test on
// failure.
func OperationSequence(t focus.TB, envelope focus.Value, want []xdr.OperationType) {
	t.Helper()
	focus.AssertOperationSequence(fatal(t), envelope, want)
}

// SignatureCount is focus.AssertSignatureCount, stopping the test on failure.
func SignatureCount(t focus.TB, envelope focus.Value, want int, opts ...focus.Option) {
	t.Helper()
	focus.AssertSignatureCount(fatal(t), envelope, want, opts...)
}

// SignaturesPresent is focus.AssertSignaturesPresent, stopping the test on
// failure.
func SignaturesPresent(t focus.TB, envelope focus.Value, expectedPubKeys ...focus.Value) {
	t.Helper()
	focus.AssertSignaturesPresent(fatal(t), envelope, expectedPubKeys...)
}

// SignatureThreshold is focus.AssertSignatureThreshold, stopping the test on
// failure.
func SignatureThreshold(t focus.TB, envelope focus.Value, threshold int, expectedPubKeys ...focus.Value) {
	t.Helper()
	focus.AssertSignatureThreshold(fatal(t), envelope, threshold, expectedPubKeys...)
}

// SignatureHints is focus.AssertSignatureHints, stopping the test on failure.
func SignatureHints(t focus.TB, envelope focus.Value, wantHints ...[4]byte) {
	t.Helper()
	focus.AssertSignatureHints(fatal(t), envelope, wantHints...)
}

// SignedBy is focus.AssertSignedBy, stopping the test on failure.
func SignedBy(t focus.TB, envelope focus.Value, wantPublicKeys ...string) {
	t.Helper()
	focus.AssertSignedBy(fatal(t), envelope, wantPublicKeys...)
}

// Succeeded is focus.AssertSucceeded, stopping the test on failure.
func Succeeded(t focus.TB, result focus.Value) {
	t.Helper()
	focus.AssertSucceeded(fatal(t), result)
}

// Failed is focus.AssertFailed, stopping the test on failure.
func Failed(t focus.TB, result focus.Value) {
	t.Helper()
	focus.AssertFailed(fatal(t), result)
}

// ResultCode is focus.AssertResultCode, stopping the test on failure.
func ResultCode(t focus.TB, result focus.Value, want string) {
	t.Helper()
	focus.AssertResultCode(fatal(t), result, want)
}

// OperationFailed is focus.AssertOperationFailed, stopping the test on failure.
func OperationFailed(t focus.TB, result focus.Value, index int, want string) {
	t.Helper()
	focus.AssertOperationFailed(fatal(t), result, index, want)
}

// OperationSucceeded is focus.AssertOperationSucceeded, stopping the test on
// failure.
func OperationSucceeded(t focus.TB, result focus.Value, index int) {
	t.Helper()
	focus.AssertOperationSucceeded(fatal(t), result, index)
}

// OperationResultCode is focus.AssertOperationResultCode, stopping the test on
// failure.
func OperationResultCode(t focus.TB, result focus.Value, index int, want string) {
	t.Helper()
	focus.AssertOperationResultCode(fatal(t), result, index, want)
}

// ConsumedFeeWithin is focus.AssertConsumedFeeWithin, stopping the test on
// failure.
func ConsumedFeeWithin(t focus.TB, result focus.Value, limit int64) {
	t.Helper()
	focus.AssertConsumedFeeWithin(fatal(t), result, limit)
}

// RefundFeeEqual is focus.AssertRefundFeeEqual, stopping the test on failure.
func RefundFeeEqual(t focus.TB, meta focus.Value, want int64) {
	t.Helper()
	focus.AssertRefundFeeEqual(fatal(t), meta, want)
}

// SimulationResourcesWithin is focus.AssertSimulationResourcesWithin, stopping
// the test on failure.
func SimulationResourcesWithin(t focus.TB, simResponse focus.Value, maxCPU, maxMem uint32) {
	t.Helper()
	focus.AssertSimulationResourcesWithin(fatal(t), simResponse, maxCPU, maxMem)
}

// EventEmitted is focus.AssertEventEmitted, stopping the test on failure.
func EventEmitted(t focus.TB, meta focus.Value, want focus.Event) {
	t.Helper()
	focus.AssertEventEmitted(fatal(t), meta, want)
}

// DiagnosticEventEmitted is focus.AssertDiagnosticEventEmitted, stopping the
// test on failure.
func DiagnosticEventEmitted(t focus.TB, meta focus.Value, want focus.Event) {
	t.Helper()
	focus.AssertDiagnosticEventEmitted(fatal(t), meta, want)
}

// EventCount is focus.AssertEventCount, stopping the test on failure.
func EventCount(t focus.TB, meta focus.Value, want int) {
	t.Helper()
	focus.AssertEventCount(fatal(t), meta, want)
}

// OperationEventEmitted is focus.AssertOperationEventEmitted, stopping the
// test on failure.
func OperationEventEmitted(t focus.TB, meta focus.Value, opIndex int, want focus.Event) {
	t.Helper()
	focus.AssertOperationEventEmitted(fatal(t), meta, opIndex, want)
}

// OperationEventCount is focus.AssertOperationEventCount, stopping the test
// on failure.
func OperationEventCount(t focus.TB, meta focus.Value, opIndex, want int) {
	t.Helper()
	focus.AssertOperationEventCount(fatal(t), meta, opIndex, want)
}

// EventsEqual is focus.AssertEventsEqual, stopping the test on failure.
func EventsEqual(t focus.TB, meta focus.Value, want []focus.Event, opts ...focus.EventOption) {
	t.Helper()
	focus.AssertEventsEqual(fatal(t), meta, want, opts...)
}

// ContractDataChanged is focus.AssertContractDataChanged, stopping the test
// on failure.
func ContractDataChanged(t focus.TB, meta focus.Value, contract string, key focus.Value, before, after focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertContractDataChanged(fatal(t), meta, contract, key, before, after, opts...)
}

// ContractUpgraded is focus.AssertContractUpgraded, stopping the test on
// failure.
func ContractUpgraded(t focus.TB, meta focus.Value, contract string, fromHash, toHash [32]byte) {
	t.Helper()
	focus.AssertContractUpgraded(fatal(t), meta, contract, fromHash, toHash)
}

// ContractNotUpgraded is focus.AssertContractNotUpgraded, stopping the test
// on failure.
func ContractNotUpgraded(t focus.TB, meta focus.Value, contract string) {
	t.Helper()
	focus.AssertContractNotUpgraded(fatal(t), meta, contract)
}

// EventsContainInOrder is focus.AssertEventsContainInOrder, stopping the
// test on failure.
func EventsContainInOrder(t focus.TB, meta focus.Value, want []focus.Event, opts ...focus.EventOption) {
	t.Helper()
	focus.AssertEventsContainInOrder(fatal(t), meta, want, opts...)
}

// Payment is focus.AssertPayment, stopping the test on failure.
func Payment(t focus.TB, envelope focus.Value, opIndex int, wantDest string, wantAmount int64, wantAsset string) {
	t.Helper()
	focus.AssertPayment(fatal(t), envelope, opIndex, wantDest, wantAmount, wantAsset)
}

// CreateAccount is focus.AssertCreateAccount, stopping the test on failure.
func CreateAccount(t focus.TB, envelope focus.Value, opIndex int, wantDest string, wantStartingBalance int64) {
	t.Helper()
	focus.AssertCreateAccount(fatal(t), envelope, opIndex, wantDest, wantStartingBalance)
}

// ChangeTrust is focus.AssertChangeTrust, stopping the test on failure.
func ChangeTrust(t focus.TB, envelope focus.Value, opIndex int, wantAsset string, wantLimit int64) {
	t.Helper()
	focus.AssertChangeTrust(fatal(t), envelope, opIndex, wantAsset, wantLimit)
}

// PathPaymentStrictSend is focus.AssertPathPaymentStrictSend, stopping the
// test on failure.
func PathPaymentStrictSend(t focus.TB, envelope focus.Value, opIndex int, wantSendAsset string, wantSendAmount int64, wantDest string, wantDestAsset string, wantDestMin int64, wantPath []string) {
	t.Helper()
	focus.AssertPathPaymentStrictSend(fatal(t), envelope, opIndex, wantSendAsset, wantSendAmount, wantDest, wantDestAsset, wantDestMin, wantPath)
}

// PathPaymentStrictReceive is focus.AssertPathPaymentStrictReceive, stopping
// the test on failure.
func PathPaymentStrictReceive(t focus.TB, envelope focus.Value, opIndex int, wantSendAsset string, wantSendMax int64, wantDest string, wantDestAsset string, wantDestAmount int64, wantPath []string) {
	t.Helper()
	focus.AssertPathPaymentStrictReceive(fatal(t), envelope, opIndex, wantSendAsset, wantSendMax, wantDest, wantDestAsset, wantDestAmount, wantPath)
}

// PathPaymentStrictSendResult is focus.AssertPathPaymentStrictSendResult,
// stopping the test on failure.
func PathPaymentStrictSendResult(t focus.TB, result focus.Value, opIndex int, wantDestAmount int64) {
	t.Helper()
	focus.AssertPathPaymentStrictSendResult(fatal(t), result, opIndex, wantDestAmount)
}

// PathPaymentStrictReceiveResult is
// focus.AssertPathPaymentStrictReceiveResult, stopping the test on failure.
func PathPaymentStrictReceiveResult(t focus.TB, result focus.Value, opIndex int, wantSendAmount int64) {
	t.Helper()
	focus.AssertPathPaymentStrictReceiveResult(fatal(t), result, opIndex, wantSendAmount)
}

// SorobanResources is focus.AssertSorobanResources, stopping the test on
// failure.
func SorobanResources(t focus.TB, envelope focus.Value, maxInstructions uint32, readBytes, writeBytes uint32) {
	t.Helper()
	focus.AssertSorobanResources(fatal(t), envelope, maxInstructions, readBytes, writeBytes)
}

// SorobanAuthSignatures is focus.AssertSorobanAuthSignatures, stopping the
// test on failure.
func SorobanAuthSignatures(t focus.TB, authEntries focus.Value, networkPassphrase string, opts ...focus.SorobanAuthSignatureOptions) {
	t.Helper()
	focus.AssertSorobanAuthSignatures(fatal(t), authEntries, networkPassphrase, opts...)
}

// SorobanAuthSignaturesValid is focus.AssertSorobanAuthSignaturesValid,
// stopping the test on failure.
func SorobanAuthSignaturesValid(t focus.TB, envelope focus.Value, networkPassphrase string, ledger uint32, opts ...focus.Option) {
	t.Helper()
	focus.AssertSorobanAuthSignaturesValid(fatal(t), envelope, networkPassphrase, ledger, opts...)
}

// SEP10Challenge is focus.AssertSEP10Challenge, stopping the test on
// failure.
func SEP10Challenge(
	t focus.TB, envelope focus.Value, serverAccount, homeDomain, networkPassphrase string, opts ...focus.SEP10Option,
) {
	t.Helper()
	focus.AssertSEP10Challenge(fatal(t), envelope, serverAccount, homeDomain, networkPassphrase, opts...)
}

// InvokeHostFunctionArgs is focus.AssertInvokeHostFunctionArgs, stopping the test on failure.
func InvokeHostFunctionArgs(t focus.TB, op focus.Value, wantContractID, wantFunction string, wantArgs []any, opts ...focus.Option) {
	t.Helper()
	focus.AssertInvokeHostFunctionArgs(fatal(t), op, wantContractID, wantFunction, wantArgs, opts...)
}

// ResourceFee is focus.AssertResourceFee, stopping the test on failure.
func ResourceFee(t focus.TB, envelope focus.Value, wantFee int64) {
	t.Helper()
	focus.AssertResourceFee(fatal(t), envelope, wantFee)
}

// ContractDataDurability is focus.AssertContractDataDurability, stopping the
// test on failure.
func ContractDataDurability(t focus.TB, metaInput focus.Value, contractID string, key focus.Value, wantDurability xdr.ContractDataDurability, opts ...focus.Option) {
	t.Helper()
	focus.AssertContractDataDurability(fatal(t), metaInput, contractID, key, wantDurability, opts...)
}

// ReturnValue is focus.AssertReturnValue, stopping the test on failure.
func ReturnValue(t focus.TB, meta focus.Value, want focus.Value) {
	t.Helper()
	focus.AssertReturnValue(fatal(t), meta, want)
}

// ReturnValueWithSpec is focus.AssertReturnValueWithSpec, stopping the test
// on failure.
func ReturnValueWithSpec(t focus.TB, meta focus.Value, want focus.Value, function string, spec []xdr.ScSpecEntry) {
	t.Helper()
	focus.AssertReturnValueWithSpec(fatal(t), meta, want, function, spec)
}

// ContractTrapped is focus.AssertContractTrapped, stopping the test on failure.
func ContractTrapped(t focus.TB, result focus.Value) {
	t.Helper()
	focus.AssertContractTrapped(fatal(t), result)
}

// ContractTrappedWith is focus.AssertContractTrappedWith, stopping the test
// on failure.
func ContractTrappedWith(t focus.TB, result focus.Value, want string) {
	t.Helper()
	focus.AssertContractTrappedWith(fatal(t), result, want)
}

// SimulationSucceeded is focus.AssertSimulationSucceeded, stopping the test on
// failure.
func SimulationSucceeded(t focus.TB, result *simulate.SimulateResult) {
	t.Helper()
	focus.AssertSimulationSucceeded(fatal(t), result)
}

// SimulatedReturnValue is focus.AssertSimulatedReturnValue, stopping the test
// on failure.
func SimulatedReturnValue(t focus.TB, result *simulate.SimulateResult, want focus.Value) {
	t.Helper()
	focus.AssertSimulatedReturnValue(fatal(t), result, want)
}

// InstructionsBelow is focus.AssertInstructionsBelow, stopping the test on
// failure.
func InstructionsBelow(t focus.TB, result *simulate.SimulateResult, limit uint32) {
	t.Helper()
	focus.AssertInstructionsBelow(fatal(t), result, limit)
}

// ContractError is focus.AssertContractError, stopping the test on failure.
func ContractError(t focus.TB, metaOrResult focus.Value, wantType xdr.ScErrorType, wantCode uint32) {
	t.Helper()
	focus.AssertContractError(fatal(t), metaOrResult, wantType, wantCode)
}

// ConstructorState is focus.AssertConstructorState, stopping the test on
// failure.
func ConstructorState(t focus.TB, meta focus.Value, want focus.ConstructorState) {
	t.Helper()
	focus.AssertConstructorState(fatal(t), meta, want)
}

// ContractOwner is focus.AssertContractOwner, stopping the test on failure.
func ContractOwner(t focus.TB, meta focus.Value, contractID, wantOwner string) {
	t.Helper()
	focus.AssertContractOwner(fatal(t), meta, contractID, wantOwner)
}

// ContractInstanceOwner is focus.AssertContractInstanceOwner, stopping the test
// on failure.
func ContractInstanceOwner(t focus.TB, metaInput focus.Value, contractID, wantOwnerAddress string, opts ...focus.Option) {
	t.Helper()
	focus.AssertContractInstanceOwner(fatal(t), metaInput, contractID, wantOwnerAddress, opts...)
}

// ContractCreatedAt is focus.AssertContractCreatedAt, stopping the test on
// failure.
func ContractCreatedAt(t focus.TB, envelopeOrMeta focus.Value, wantAddress string, opts ...focus.Option) {
	t.Helper()
	focus.AssertContractCreatedAt(fatal(t), envelopeOrMeta, wantAddress, opts...)
}

// ContractAuthValid is focus.AssertContractAuthValid, stopping the test on
// failure.
func ContractAuthValid(t focus.TB, envelope focus.Value, expectedInvoker string, expectedCall focus.ContractCall) {
	t.Helper()
	focus.AssertContractAuthValid(fatal(t), envelope, expectedInvoker, expectedCall)
}

// DiagnosticEventOrder is focus.AssertDiagnosticEventOrder, stopping the test
// on failure.
func DiagnosticEventOrder(t focus.TB, meta focus.Value, want []focus.DiagnosticEventMatch) {
	t.Helper()
	focus.AssertDiagnosticEventOrder(fatal(t), meta, want)
}

// DiagnosticEventTimeline is focus.AssertDiagnosticEventTimeline, stopping the
// test on failure.
func DiagnosticEventTimeline(t focus.TB, meta focus.Value, want focus.DiagnosticTimeline) {
	t.Helper()
	focus.AssertDiagnosticEventTimeline(fatal(t), meta, want)
}

// LedgerKeyEqual is focus.AssertLedgerKeyEqual, stopping the test on failure.
func LedgerKeyEqual(t focus.TB, want, got focus.Value) {
	t.Helper()
	focus.AssertLedgerKeyEqual(fatal(t), want, got)
}

// EntryCreated is focus.AssertEntryCreated, stopping the test on failure.
func EntryCreated(t focus.TB, meta, key focus.Value) {
	t.Helper()
	focus.AssertEntryCreated(fatal(t), meta, key)
}

// EntryModified is focus.AssertEntryModified, stopping the test on failure.
func EntryModified(t focus.TB, meta, key focus.Value) {
	t.Helper()
	focus.AssertEntryModified(fatal(t), meta, key)
}

// EntryDeleted is focus.AssertEntryDeleted, stopping the test on failure.
func EntryDeleted(t focus.TB, meta, key focus.Value) {
	t.Helper()
	focus.AssertEntryDeleted(fatal(t), meta, key)
}

// LedgerEntryState is focus.AssertLedgerEntryState, stopping the test on
// failure.
func LedgerEntryState(t focus.TB, meta, key focus.Value, wantState focus.EntryStateTransition) {
	t.Helper()
	focus.AssertLedgerEntryState(fatal(t), meta, key, wantState)
}

// BalanceChanged is focus.AssertBalanceChanged, stopping the test on failure.
func BalanceChanged(t focus.TB, meta, account, asset focus.Value, delta int64, opts ...focus.Option) {
	t.Helper()
	focus.AssertBalanceChanged(fatal(t), meta, account, asset, delta, opts...)
}

// BalanceChangeRange is focus.AssertBalanceChangeRange, stopping the test on
// failure.
func BalanceChangeRange(
	t focus.TB, meta, account, asset focus.Value, minDelta, maxDelta int64, opts ...focus.Option,
) {
	t.Helper()
	focus.AssertBalanceChangeRange(fatal(t), meta, account, asset, minDelta, maxDelta, opts...)
}

// TrustlineModified is focus.AssertTrustlineModified, stopping the test on
// failure.
func TrustlineModified(t focus.TB, meta, account, asset focus.Value, expectedLimit int64) {
	t.Helper()
	focus.AssertTrustlineModified(fatal(t), meta, account, asset, expectedLimit)
}

// SignersEqual is focus.AssertSignersEqual, stopping the test on failure.
func SignersEqual(t focus.TB, meta, account focus.Value, want map[string]uint32) {
	t.Helper()
	focus.AssertSignersEqual(fatal(t), meta, account, want)
}

// ThresholdsEqual is focus.AssertThresholdsEqual, stopping the test on
// failure.
func ThresholdsEqual(t focus.TB, meta, account, want focus.Value) {
	t.Helper()
	focus.AssertThresholdsEqual(fatal(t), meta, account, want)
}

// HashSigner is focus.AssertHashSigner, stopping the test on failure.
func HashSigner(t focus.TB, opOrEntry focus.Value, hash [32]byte, wantWeight uint32, opts ...focus.Option) {
	t.Helper()
	focus.AssertHashSigner(fatal(t), opOrEntry, hash, wantWeight, opts...)
}

// PreAuthTxSigner is focus.AssertPreAuthTxSigner, stopping the test on
// failure.
func PreAuthTxSigner(t focus.TB, opOrEntry focus.Value, txHash [32]byte, wantWeight uint32, opts ...focus.Option) {
	t.Helper()
	focus.AssertPreAuthTxSigner(fatal(t), opOrEntry, txHash, wantWeight, opts...)
}

// FailedOperations is focus.AssertFailedOperations, stopping the test on
// failure.
func FailedOperations(t focus.TB, result focus.Value, want ...int) {
	t.Helper()
	focus.AssertFailedOperations(fatal(t), result, want...)
}

// FeeBump is focus.AssertFeeBump, stopping the test on failure.
func FeeBump(t focus.TB, envelope focus.Value, want bool) {
	t.Helper()
	focus.AssertFeeBump(fatal(t), envelope, want)
}

// FeeBumpInner is focus.AssertFeeBumpInner, stopping the test on failure.
func FeeBumpInner(t focus.TB, envelope focus.Value, innerCheck func(inner focus.Value) bool) {
	t.Helper()
	focus.AssertFeeBumpInner(fatal(t), envelope, innerCheck)
}

// NoEvents is focus.AssertNoEvents, stopping the test on failure.
func NoEvents(t focus.TB, meta focus.Value) {
	t.Helper()
	focus.AssertNoEvents(fatal(t), meta)
}

// OperationType is focus.AssertOperationType, stopping the test on failure.
func OperationType(t focus.TB, envelope focus.Value, index int, want string) {
	t.Helper()
	focus.AssertOperationType(fatal(t), envelope, index, want)
}

// ClawbackOp is focus.AssertClawbackOp, stopping the test on failure.
func ClawbackOp(t focus.TB, envelope focus.Value, index int, from, asset focus.Value, amount int64) {
	t.Helper()
	focus.AssertClawbackOp(fatal(t), envelope, index, from, asset, amount)
}

// ClawbackClaimableBalanceOp is focus.AssertClawbackClaimableBalanceOp,
// stopping the test on failure.
func ClawbackClaimableBalanceOp(t focus.TB, envelope focus.Value, index int, balanceID focus.Value) {
	t.Helper()
	focus.AssertClawbackClaimableBalanceOp(fatal(t), envelope, index, balanceID)
}

// BalanceForfeited is focus.AssertBalanceForfeited, stopping the test on
// failure.
func BalanceForfeited(t focus.TB, meta, account, asset focus.Value, amount int64) {
	t.Helper()
	focus.AssertBalanceForfeited(fatal(t), meta, account, asset, amount)
}

// ClaimableBalanceRevoked is focus.AssertClaimableBalanceRevoked, stopping the
// test on failure.
func ClaimableBalanceRevoked(t focus.TB, meta, balanceID focus.Value) {
	t.Helper()
	focus.AssertClaimableBalanceRevoked(fatal(t), meta, balanceID)
}

// ClawbackClaimableBalanceMeta is focus.AssertClawbackClaimableBalanceMeta,
// stopping the test on failure.
func ClawbackClaimableBalanceMeta(t focus.TB, meta focus.Value, wantBalanceID focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertClawbackClaimableBalanceMeta(fatal(t), meta, wantBalanceID, opts...)
}

// ClaimClaimableBalance is focus.AssertClaimClaimableBalance, stopping the
// test on failure.
func ClaimClaimableBalance(t focus.TB, env xdr.TransactionEnvelope, meta, result focus.Value, index int, balanceID, claimant focus.Value, wantCode string) {
	t.Helper()
	focus.AssertClaimClaimableBalance(fatal(t), env, meta, result, index, balanceID, claimant, wantCode)
}

// EntrySponsoredBy is focus.AssertEntrySponsoredBy, stopping the test on
// failure.
func EntrySponsoredBy(t focus.TB, meta, targetEntry, sponsorAccount focus.Value) {
	t.Helper()
	focus.AssertEntrySponsoredBy(fatal(t), meta, targetEntry, sponsorAccount)
}

// InflationPayouts is focus.AssertInflationPayouts, stopping the test on
// failure.
func InflationPayouts(t focus.TB, result focus.Value, want []focus.InflationPayout) {
	t.Helper()
	focus.AssertInflationPayouts(fatal(t), result, want)
}

// InflationPaid is focus.AssertInflationPaid, stopping the test on failure.
func InflationPaid(t focus.TB, result, account focus.Value, amount int64) {
	t.Helper()
	focus.AssertInflationPaid(fatal(t), result, account, amount)
}

// FeePool is focus.AssertFeePool, stopping the test on failure.
func FeePool(t focus.TB, header focus.Value, want int64) {
	t.Helper()
	focus.AssertFeePool(fatal(t), header, want)
}

// FeePoolChanged is focus.AssertFeePoolChanged, stopping the test on failure.
func FeePoolChanged(t focus.TB, before, after focus.Value, delta int64) {
	t.Helper()
	focus.AssertFeePoolChanged(fatal(t), before, after, delta)
}

// ClaimableBalanceCreated is focus.AssertClaimableBalanceCreated, stopping the
// test on failure.
func ClaimableBalanceCreated(t focus.TB, meta, claimant focus.Value, amount int64) {
	t.Helper()
	focus.AssertClaimableBalanceCreated(fatal(t), meta, claimant, amount)
}

// ClaimableBalanceID is focus.AssertClaimableBalanceID, stopping the test on
// failure.
func ClaimableBalanceID(t focus.TB, result focus.Value, wantID focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertClaimableBalanceID(fatal(t), result, wantID, opts...)
}

// ContractWasmHash is focus.AssertContractWasmHash, stopping the test on
// failure.
func ContractWasmHash(t focus.TB, op focus.Value, wantHash [32]byte, opts ...focus.Option) {
	t.Helper()
	focus.AssertContractWasmHash(fatal(t), op, wantHash, opts...)
}

// AccountDataEqual is focus.AssertAccountDataEqual, stopping the test on
// failure.
func AccountDataEqual(t focus.TB, meta focus.Value, key string, value focus.Value) {
	t.Helper()
	focus.AssertAccountDataEqual(fatal(t), meta, key, value)
}

// AccountDataEqualFor is focus.AssertAccountDataEqualFor, stopping the test on
// failure.
func AccountDataEqualFor(t focus.TB, meta, account focus.Value, key string, value focus.Value) {
	t.Helper()
	focus.AssertAccountDataEqualFor(fatal(t), meta, account, key, value)
}

// AccountDataDeleted is focus.AssertAccountDataDeleted, stopping the test on
// failure.
func AccountDataDeleted(t focus.TB, meta focus.Value, key string) {
	t.Helper()
	focus.AssertAccountDataDeleted(fatal(t), meta, key)
}

// LiquidityPoolDeposit is focus.AssertLiquidityPoolDeposit, stopping the test
// on failure.
func LiquidityPoolDeposit(t focus.TB, input focus.Value, args ...any) {
	t.Helper()
	focus.AssertLiquidityPoolDeposit(fatal(t), input, args...)
}

// LiquidityPoolWithdrawal is focus.AssertLiquidityPoolWithdrawal, stopping the
// test on failure.
func LiquidityPoolWithdrawal(t focus.TB, meta, pool focus.Value, want focus.PoolChange) {
	t.Helper()
	focus.AssertLiquidityPoolWithdrawal(fatal(t), meta, pool, want)
}

// OfferCreated is focus.AssertOfferCreated, stopping the test on failure.
func OfferCreated(t focus.TB, meta focus.Value, want focus.Offer) {
	t.Helper()
	focus.AssertOfferCreated(fatal(t), meta, want)
}

// TradeExecuted is focus.AssertTradeExecuted, stopping the test on failure.
func TradeExecuted(t focus.TB, value focus.Value, want focus.Trade) {
	t.Helper()
	focus.AssertTradeExecuted(fatal(t), value, want)
}

// TradeVolume is focus.AssertTradeVolume, stopping the test on failure.
func TradeVolume(
	t focus.TB,
	resultInput focus.Value,
	sellerAccount string,
	soldAsset, boughtAsset string,
	wantSoldAmount, wantBoughtAmount int64,
	opts ...focus.Option,
) {
	t.Helper()
	focus.AssertTradeVolume(fatal(t), resultInput, sellerAccount, soldAsset, boughtAsset,
		wantSoldAmount, wantBoughtAmount, opts...)
}

// Snapshot is focus.AssertSnapshot, stopping the test on failure.
func Snapshot(t focus.TB, name, got string, opts ...focus.SnapshotOption) {
	t.Helper()
	focus.AssertSnapshot(fatal(t), name, got, opts...)
}

// FailureSnapshot is focus.AssertFailureSnapshot, stopping the test on
// failure.
func FailureSnapshot(t focus.TB, name string, fn func(focus.TB), opts ...focus.SnapshotOption) {
	t.Helper()
	focus.AssertFailureSnapshot(fatal(t), name, fn, opts...)
}

// ClaimPredicateTree is focus.AssertClaimPredicateTree, stopping the test on failure.
func ClaimPredicateTree(t focus.TB, opOrEntry focus.Value, claimantIndex int, wantPredicate xdr.ClaimPredicate, opts ...focus.Option) {
	t.Helper()
	focus.AssertClaimPredicateTree(fatal(t), opOrEntry, claimantIndex, wantPredicate, opts...)
}

// LiquidityPoolShares is focus.AssertLiquidityPoolShares, stopping the test on failure.
func LiquidityPoolShares(t focus.TB, metaInput focus.Value, poolID string, wantShareDelta int64, opts ...focus.Option) {
	t.Helper()
	focus.AssertLiquidityPoolShares(fatal(t), metaInput, poolID, wantShareDelta, opts...)
}

// ContractPanicReason is focus.AssertContractPanicReason, stopping the test on failure.
func ContractPanicReason(t focus.TB, resultOrMeta focus.Value, wantReason any, opts ...focus.Option) {
	t.Helper()
	focus.AssertContractPanicReason(fatal(t), resultOrMeta, wantReason, opts...)
}

// TrustlineFlags is focus.AssertTrustlineFlags, stopping the test on failure.
func TrustlineFlags(t focus.TB, metaOrEntry focus.Value, account string, asset string, wantFlags uint32, opts ...focus.Option) {
	t.Helper()
	focus.AssertTrustlineFlags(fatal(t), metaOrEntry, account, asset, wantFlags, opts...)
}

// SetTrustLineFlags is focus.AssertSetTrustLineFlags, stopping the test on failure.
func SetTrustLineFlags(t focus.TB, op focus.Value, wantTrustor string, wantAsset xdr.Asset, wantSet, wantClear uint32, opts ...focus.Option) {
	t.Helper()
	focus.AssertSetTrustLineFlags(fatal(t), op, wantTrustor, wantAsset, wantSet, wantClear, opts...)
}

// AccountFlags is focus.AssertAccountFlags, stopping the test on failure.
func AccountFlags(t focus.TB, op focus.Value, wantSet, wantClear xdr.AccountFlags, opts ...focus.Option) {
	t.Helper()
	focus.AssertAccountFlags(fatal(t), op, wantSet, wantClear, opts...)
}

// ClawbackRevocation is focus.AssertClawbackRevocation, stopping the test on failure.
func ClawbackRevocation(t focus.TB, metaInput focus.Value, fromAccount, asset string, wantClawbackAmount int64, opts ...focus.Option) {
	t.Helper()
	focus.AssertClawbackRevocation(fatal(t), metaInput, fromAccount, asset, wantClawbackAmount, opts...)
}

// FeeBumpInnerResultCode is focus.AssertFeeBumpInnerResultCode, stopping the test on failure.
func FeeBumpInnerResultCode(t focus.TB, resultInput focus.Value, wantInnerCode string, opts ...focus.Option) {
	t.Helper()
	focus.AssertFeeBumpInnerResultCode(fatal(t), resultInput, wantInnerCode, opts...)
}

// SponsorshipTransition is focus.AssertSponsorshipTransition, stopping the test on failure.
func SponsorshipTransition(t focus.TB, metaInput focus.Value, targetKey string, wantPrevSponsor, wantNewSponsor string, opts ...focus.Option) {
	t.Helper()
	focus.AssertSponsorshipTransition(fatal(t), metaInput, targetKey, wantPrevSponsor, wantNewSponsor, opts...)
}

// RevokeSponsorship is focus.AssertRevokeSponsorship, stopping the test on failure.
func RevokeSponsorship(t focus.TB, op focus.Value, wantType xdr.RevokeSponsorshipType, matcher func(xdr.RevokeSponsorshipOp) bool, opts ...focus.Option) {
	t.Helper()
	focus.AssertRevokeSponsorship(fatal(t), op, wantType, matcher, opts...)
}

// RevokeAccountSponsorship is focus.AssertRevokeAccountSponsorship, stopping the test on failure.
func RevokeAccountSponsorship(t focus.TB, op focus.Value, accountID string, opts ...focus.Option) {
	t.Helper()
	focus.AssertRevokeAccountSponsorship(fatal(t), op, accountID, opts...)
}

// RevokeSignerSponsorship is focus.AssertRevokeSignerSponsorship, stopping the test on failure.
func RevokeSignerSponsorship(t focus.TB, op focus.Value, accountID string, signerKey xdr.SignerKey, opts ...focus.Option) {
	t.Helper()
	focus.AssertRevokeSignerSponsorship(fatal(t), op, accountID, signerKey, opts...)
}

// PassiveOffer is focus.AssertPassiveOffer, stopping the test on failure.
func PassiveOffer(t focus.TB, opInput focus.Value, wantPassive bool, opts ...focus.Option) {
	t.Helper()
	focus.AssertPassiveOffer(fatal(t), opInput, wantPassive, opts...)
}

// OfferPriceRatio is focus.AssertOfferPriceRatio, stopping the test on failure.
func OfferPriceRatio(t focus.TB, opInput focus.Value, wantNumerator, wantDenominator int32, opts ...focus.Option) {
	t.Helper()
	focus.AssertOfferPriceRatio(fatal(t), opInput, wantNumerator, wantDenominator, opts...)
}

// OperationsMatch is focus.AssertOperationsMatch, stopping the test on failure.
func OperationsMatch(t focus.TB, envInput focus.Value, matchers ...focus.OpMatcher) {
	t.Helper()
	focus.AssertOperationsMatch(fatal(t), envInput, matchers...)
}

// ContractLogMessage is focus.AssertContractLogMessage, stopping the test on failure.
func ContractLogMessage(t focus.TB, metaInput focus.Value, pattern string, opts ...focus.Option) {
	t.Helper()
	focus.AssertContractLogMessage(fatal(t), metaInput, pattern, opts...)
}

// LedgerHeader is focus.AssertLedgerHeader, stopping the test on failure.
func LedgerHeader(t focus.TB, header focus.Value, wantSeq, wantBaseFee, wantBaseReserve uint32) {
	t.Helper()
	focus.AssertLedgerHeader(fatal(t), header, wantSeq, wantBaseFee, wantBaseReserve)
}

// FootprintExact is focus.AssertFootprintExact, stopping the test on failure.
func FootprintExact(t focus.TB, envelope focus.Value, wantReadOnly, wantReadWrite []string, opts ...focus.Option) {
	t.Helper()
	focus.AssertFootprintExact(fatal(t), envelope, wantReadOnly, wantReadWrite, opts...)
}

// FootprintContains is focus.AssertFootprintContains, stopping the test on failure.
func FootprintContains(t focus.TB, envelope focus.Value, readOnlyKeys, readWriteKeys []string, opts ...focus.Option) {
	t.Helper()
	focus.AssertFootprintContains(fatal(t), envelope, readOnlyKeys, readWriteKeys, opts...)
}

// SignerWeight is focus.AssertSignerWeight, stopping the test on failure.
func SignerWeight(t focus.TB, opOrEntry focus.Value, signerKey string, wantWeight uint32, opts ...focus.Option) {
	t.Helper()
	focus.AssertSignerWeight(fatal(t), opOrEntry, signerKey, wantWeight, opts...)
}

// LiquidityPoolWithdraw is focus.AssertLiquidityPoolWithdraw, stopping the
// test on failure.
func LiquidityPoolWithdraw(
	t focus.TB, op focus.Value, poolID focus.Value, shares xdr.Int64, minA, minB xdr.Int64, opts ...focus.Option,
) {
	t.Helper()
	focus.AssertLiquidityPoolWithdraw(fatal(t), op, poolID, shares, minA, minB, opts...)
}

// LedgerCloseMetaProtocol is focus.AssertLedgerCloseMetaProtocol, stopping
// the test on failure.
func LedgerCloseMetaProtocol(t focus.TB, meta focus.Value, wantProtocol uint32, opts ...focus.Option) {
	t.Helper()
	focus.AssertLedgerCloseMetaProtocol(fatal(t), meta, wantProtocol, opts...)
}

// LedgerCloseTime is focus.AssertLedgerCloseTime, stopping the test on
// failure.
func LedgerCloseTime(t focus.TB, meta focus.Value, minUnix, maxUnix int64, opts ...focus.Option) {
	t.Helper()
	focus.AssertLedgerCloseTime(fatal(t), meta, minUnix, maxUnix, opts...)
}

// AccountThresholds is focus.AssertAccountThresholds, stopping the test on failure.
func AccountThresholds(
	t focus.TB,
	opOrEntry focus.Value,
	wantMasterWeight, wantLow, wantMed, wantHigh uint32,
	opts ...focus.Option,
) {
	t.Helper()
	focus.AssertAccountThresholds(fatal(t), opOrEntry, wantMasterWeight, wantLow, wantMed, wantHigh, opts...)
}

// AssetTransfer is focus.AssertAssetTransfer, stopping the test on failure.
func AssetTransfer(t focus.TB, meta focus.Value, want focus.TransferEvent, opts ...focus.Option) {
	t.Helper()
	focus.AssertAssetTransfer(fatal(t), meta, want, opts...)
}

// AssetEvents is focus.AssertAssetEvents, stopping the test on failure.
func AssetEvents(t focus.TB, meta focus.Value, want []focus.AssetEvent, opts ...focus.Option) {
	t.Helper()
	focus.AssertAssetEvents(fatal(t), meta, want, opts...)
}

// FeeEvents is focus.AssertFeeEvents, stopping the test on failure.
func FeeEvents(t focus.TB, meta focus.Value, want ...focus.FeeEvent) {
	t.Helper()
	focus.AssertFeeEvents(fatal(t), meta, want...)
}

// NetFeeCharged is focus.AssertNetFeeCharged, stopping the test on failure.
func NetFeeCharged(t focus.TB, meta focus.Value, wantStroops int64) {
	t.Helper()
	focus.AssertNetFeeCharged(fatal(t), meta, wantStroops)
}

// TTLExtended is focus.AssertTTLExtended, stopping the test on failure.
func TTLExtended(t focus.TB, meta focus.Value, key focus.Value, wantLiveUntil uint32) {
	t.Helper()
	focus.AssertTTLExtended(fatal(t), meta, key, wantLiveUntil)
}

// TTLAtLeast is focus.AssertTTLAtLeast, stopping the test on failure.
func TTLAtLeast(t focus.TB, meta focus.Value, key focus.Value, minLiveUntil uint32) {
	t.Helper()
	focus.AssertTTLAtLeast(fatal(t), meta, key, minLiveUntil)
}

// TTLExtendedBy is focus.AssertTTLExtendedBy, stopping the test on failure.
func TTLExtendedBy(t focus.TB, meta focus.Value, key focus.Value, ledgers uint32) {
	t.Helper()
	focus.AssertTTLExtendedBy(fatal(t), meta, key, ledgers)
}

// EntryRestored is focus.AssertEntryRestored, stopping the test on failure.
func EntryRestored(t focus.TB, meta, key focus.Value) {
	t.Helper()
	focus.AssertEntryRestored(fatal(t), meta, key)
}

// NoEntriesRestored is focus.AssertNoEntriesRestored, stopping the test on failure.
func NoEntriesRestored(t focus.TB, meta focus.Value) {
	t.Helper()
	focus.AssertNoEntriesRestored(fatal(t), meta)
}

// RestoredTTL is focus.AssertRestoredTTL, stopping the test on failure.
func RestoredTTL(t focus.TB, meta, key focus.Value, wantLiveUntil uint32) {
	t.Helper()
	focus.AssertRestoredTTL(fatal(t), meta, key, wantLiveUntil)
}

// SimulatedAuth is focus.AssertSimulatedAuth, stopping the test on failure.
func SimulatedAuth(t focus.TB, sim focus.Value, expectedInvoker string, expectedCall focus.ContractCall) {
	t.Helper()
	focus.AssertSimulatedAuth(fatal(t), sim, expectedInvoker, expectedCall)
}

// SimulatedMinResourceFeeBelow is focus.AssertSimulatedMinResourceFeeBelow, stopping the test on failure.
func SimulatedMinResourceFeeBelow(t focus.TB, sim focus.Value, stroops int64) {
	t.Helper()
	focus.AssertSimulatedMinResourceFeeBelow(fatal(t), sim, stroops)
}

// RestoreRequired is focus.AssertRestoreRequired, stopping the test on failure.
func RestoreRequired(t focus.TB, sim focus.Value) {
	t.Helper()
	focus.AssertRestoreRequired(fatal(t), sim)
}

// NoRestoreRequired is focus.AssertNoRestoreRequired, stopping the test on failure.
func NoRestoreRequired(t focus.TB, sim focus.Value) {
	t.Helper()
	focus.AssertNoRestoreRequired(fatal(t), sim)
}

// SimulatedWrites is focus.AssertSimulatedWrites, stopping the test on failure.
func SimulatedWrites(t focus.TB, sim focus.Value, keys ...focus.Value) {
	t.Helper()
	focus.AssertSimulatedWrites(fatal(t), sim, keys...)
}

// EvictedKeys is focus.AssertEvictedKeys, stopping the test on failure.
func EvictedKeys(t focus.TB, lcm focus.Value, want ...focus.Value) {
	t.Helper()
	focus.AssertEvictedKeys(fatal(t), lcm, want...)
}

// KeyEvicted is focus.AssertKeyEvicted, stopping the test on failure.
func KeyEvicted(t focus.TB, lcm, key focus.Value) {
	t.Helper()
	focus.AssertKeyEvicted(fatal(t), lcm, key)
}

// LiveSorobanStateSize is focus.AssertLiveSorobanStateSize, stopping the test
// on failure.
func LiveSorobanStateSize(t focus.TB, lcm focus.Value, minimum, maximum uint64) {
	t.Helper()
	focus.AssertLiveSorobanStateSize(fatal(t), lcm, minimum, maximum)
}

// TransactionInLedger is focus.AssertTransactionInLedger, stopping the test on
// failure.
func TransactionInLedger(t focus.TB, lcm, txHash focus.Value) {
	t.Helper()
	focus.AssertTransactionInLedger(fatal(t), lcm, txHash)
}

// UpgradeApplied is focus.AssertUpgradeApplied, stopping the test on failure.
func UpgradeApplied(t focus.TB, lcm, upgradeType focus.Value) {
	t.Helper()
	focus.AssertUpgradeApplied(fatal(t), lcm, upgradeType)
}

// ArchivedEntries is focus.AssertArchivedEntries, stopping the test on failure.
func ArchivedEntries(t focus.TB, envelope focus.Value, wantKeys ...focus.Value) {
	t.Helper()
	focus.AssertArchivedEntries(fatal(t), envelope, wantKeys...)
}

// NoArchivedEntries is focus.AssertNoArchivedEntries, stopping the test on
// failure.
func NoArchivedEntries(t focus.TB, envelope focus.Value) {
	t.Helper()
	focus.AssertNoArchivedEntries(fatal(t), envelope)
}

// AccountMerge is focus.AssertAccountMerge, stopping the test on failure.
func AccountMerge(t focus.TB, envelope, result focus.Value, opIndex int, wantDest string, wantSourceBalance int64) {
	t.Helper()
	focus.AssertAccountMerge(fatal(t), envelope, result, opIndex, wantDest, wantSourceBalance)
}

// AccountMergeFailed is focus.AssertAccountMergeFailed, stopping the test on failure.
func AccountMergeFailed(t focus.TB, result focus.Value, opIndex int, want string) {
	t.Helper()
	focus.AssertAccountMergeFailed(fatal(t), result, opIndex, want)
}

// AccountMergeMeta is focus.AssertAccountMergeMeta, stopping the test on failure.
func AccountMergeMeta(t focus.TB, meta, account focus.Value) {
	t.Helper()
	focus.AssertAccountMergeMeta(fatal(t), meta, account)
}

// BumpSequence is focus.AssertBumpSequence, stopping the test on failure.
func BumpSequence(t focus.TB, envelope, result focus.Value, opIndex int, wantBumpTo int64, wantCode string) {
	t.Helper()
	focus.AssertBumpSequence(fatal(t), envelope, result, opIndex, wantBumpTo, wantCode)
}

// BumpSequenceMeta is focus.AssertBumpSequenceMeta, stopping the test on failure.
func BumpSequenceMeta(t focus.TB, meta, account focus.Value, wantSeq int64) {
	t.Helper()
	focus.AssertBumpSequenceMeta(fatal(t), meta, account, wantSeq)
}

// OperationFailedOrSucceeded is focus.AssertOperationFailedOrSucceeded, stopping the test on failure.
func OperationFailedOrSucceeded(t focus.TB, result focus.Value, opIndex int, wantCode string) {
	t.Helper()
	focus.AssertOperationFailedOrSucceeded(fatal(t), result, opIndex, wantCode)
}

// LedgerUpgrades is focus.AssertLedgerUpgrades, stopping the test on failure.
func LedgerUpgrades(t focus.TB, meta focus.Value, want ...focus.Upgrade) {
	t.Helper()
	focus.AssertLedgerUpgrades(fatal(t), meta, want...)
}

// LedgerUpgradesUnordered is focus.AssertLedgerUpgradesUnordered, stopping the test on failure.
func LedgerUpgradesUnordered(t focus.TB, meta focus.Value, want ...focus.Upgrade) {
	t.Helper()
	focus.AssertLedgerUpgradesUnordered(fatal(t), meta, want...)
}

// LedgerUpgradeVersion is focus.AssertLedgerUpgradeVersion, stopping the test on failure.
func LedgerUpgradeVersion(t focus.TB, meta focus.Value, wantVersion uint32) {
	t.Helper()
	focus.AssertLedgerUpgradeVersion(fatal(t), meta, wantVersion)
}

// LedgerUpgradeBaseFee is focus.AssertLedgerUpgradeBaseFee, stopping the test on failure.
func LedgerUpgradeBaseFee(t focus.TB, meta focus.Value, wantBaseFee uint32) {
	t.Helper()
	focus.AssertLedgerUpgradeBaseFee(fatal(t), meta, wantBaseFee)
}

// LedgerUpgradeBaseReserve is focus.AssertLedgerUpgradeBaseReserve, stopping the test on failure.
func LedgerUpgradeBaseReserve(t focus.TB, meta focus.Value, wantBaseReserve uint32) {
	t.Helper()
	focus.AssertLedgerUpgradeBaseReserve(fatal(t), meta, wantBaseReserve)
}

// LedgerUpgradeConfig is focus.AssertLedgerUpgradeConfig, stopping the test on failure.
func LedgerUpgradeConfig(t focus.TB, meta focus.Value, wantKey xdr.ConfigUpgradeSetKey) {
	t.Helper()
	focus.AssertLedgerUpgradeConfig(fatal(t), meta, wantKey)
}

// SetOptions is focus.AssertSetOptions, stopping the test on failure.
func SetOptions(t focus.TB, opOrEntry focus.Value, want focus.SetOptionsWant, opts ...focus.Option) {
	t.Helper()
	focus.AssertSetOptions(fatal(t), opOrEntry, want, opts...)
}

// SponsoringPair is focus.AssertSponsoringPair, stopping the test on failure.
func SponsoringPair(
	t focus.TB, envelope focus.Value, txSourceAccount string,
	wantSponsor, wantSponsored string, wantEnclosed []int, opts ...focus.Option,
) {
	t.Helper()
	focus.AssertSponsoringPair(fatal(t), envelope, txSourceAccount, wantSponsor, wantSponsored, wantEnclosed, opts...)
}

// SEP41Transfer is focus.AssertSEP41Transfer, stopping the test on failure.
func SEP41Transfer(t focus.TB, meta focus.Value, want focus.TransferEvent, opts ...focus.Option) {
	t.Helper()
	focus.AssertSEP41Transfer(fatal(t), meta, want, opts...)
}

// SEP41Mint is focus.AssertSEP41Mint, stopping the test on failure.
func SEP41Mint(t focus.TB, meta focus.Value, want focus.MintEvent, opts ...focus.Option) {
	t.Helper()
	focus.AssertSEP41Mint(fatal(t), meta, want, opts...)
}

// SEP41Burn is focus.AssertSEP41Burn, stopping the test on failure.
func SEP41Burn(t focus.TB, meta focus.Value, want focus.BurnEvent, opts ...focus.Option) {
	t.Helper()
	focus.AssertSEP41Burn(fatal(t), meta, want, opts...)
}

// SEP41Approve is focus.AssertSEP41Approve, stopping the test on failure.
func SEP41Approve(t focus.TB, meta focus.Value, want focus.ApproveEvent, opts ...focus.Option) {
	t.Helper()
	focus.AssertSEP41Approve(fatal(t), meta, want, opts...)
}

// SEP41Conservation is focus.AssertSEP41Conservation, stopping the test on failure.
func SEP41Conservation(t focus.TB, meta focus.Value, contractID string, wantSupplyDelta focus.Value, opts ...focus.Option) {
	t.Helper()
	focus.AssertSEP41Conservation(fatal(t), meta, contractID, wantSupplyDelta, opts...)
}
