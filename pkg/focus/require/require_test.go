package require_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focus/require"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "pkg", "fuzz", "testdata", name))
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return strings.TrimSpace(string(b))
}

func envelope(t *testing.T, amount int64) string {
	t.Helper()

	var src, dst xdr.AccountId
	if err := src.SetAddress("GCJNHFXJEQEY54NPKU4DBMT5WOBJUHMYSFBDAQF4OMTEGJN4BQU7ZST6"); err != nil {
		t.Fatalf("parsing source: %v", err)
	}
	if err := dst.SetAddress("GAPB7YMUQ6MPQ23PTFDNBZP7HGGTZPI2DT5JJURUOIXNPLGHW2O3WYXZ"); err != nil {
		t.Fatalf("parsing destination: %v", err)
	}

	env := xdr.TransactionEnvelope{
		Type: xdr.EnvelopeTypeEnvelopeTypeTx,
		V1: &xdr.TransactionV1Envelope{
			Tx: xdr.Transaction{
				SourceAccount: src.ToMuxedAccount(),
				Fee:           100,
				SeqNum:        1,
				Cond:          xdr.Preconditions{Type: xdr.PreconditionTypePrecondNone},
				Memo:          xdr.Memo{Type: xdr.MemoTypeMemoNone},
				Operations: []xdr.Operation{{Body: xdr.OperationBody{
					Type: xdr.OperationTypePayment,
					PaymentOp: &xdr.PaymentOp{
						Destination: dst.ToMuxedAccount(),
						Asset:       xdr.Asset{Type: xdr.AssetTypeAssetTypeNative},
						Amount:      xdr.Int64(amount),
					},
				}}},
			},
		},
	}
	s, err := xdr.MarshalBase64(env)
	if err != nil {
		t.Fatalf("marshalling: %v", err)
	}
	return s
}

// TestEveryMirrorReportsFatally is the contract of this package: the same
// checks as pkg/focus, reported through Fatalf instead of Errorf.
//
// A mirror that quietly used Errorf would let a test continue past a failure
// the caller explicitly asked to stop on, so every wrapper is covered rather
// than a representative sample.
func TestEveryMirrorReportsFatally(t *testing.T) {
	t.Parallel()

	env := envelope(t, 100)
	other := envelope(t, 200)
	result := fixture(t, "tx_failed.res.txt")

	tests := []struct {
		name string
		call func(tb *focustest.TB)
	}{
		{"EnvelopeEqual", func(tb *focustest.TB) { require.EnvelopeEqual(tb, env, other) }},
		{"Equal", func(tb *focustest.TB) { require.Equal(tb, env, other) }},
		{"EqualAs", func(tb *focustest.TB) { require.EqualAs(tb, "TransactionEnvelope", env, other) }},
		{"ResultEqual", func(tb *focustest.TB) { require.ResultEqual(tb, result, "bad") }},
		{"MetaEqual", func(tb *focustest.TB) { require.MetaEqual(tb, "bad", "bad") }},
		{"SourceAccount", func(tb *focustest.TB) { require.SourceAccount(tb, env, "GWRONG") }},
		{"Fee", func(tb *focustest.TB) { require.Fee(tb, env, 999) }},
		{"Sequence", func(tb *focustest.TB) { require.Sequence(tb, env, 999) }},
		{"Memo", func(tb *focustest.TB) { require.Memo(tb, env, "text: nope") }},
		{"OperationCount", func(tb *focustest.TB) { require.OperationCount(tb, env, 9) }},
		{"OperationTypes", func(tb *focustest.TB) { require.OperationTypes(tb, env, "change_trust") }},
		{"SignatureCount", func(tb *focustest.TB) { require.SignatureCount(tb, env, 9) }},
		{"Succeeded", func(tb *focustest.TB) { require.Succeeded(tb, result) }},
		{"Failed", func(tb *focustest.TB) { require.Failed(tb, "bad") }},
		{"ResultCode", func(tb *focustest.TB) { require.ResultCode(tb, result, "tx_bad_seq") }},
		{"OperationFailed", func(tb *focustest.TB) { require.OperationFailed(tb, result, 0, "payment_underfunded") }},
		{"OperationSucceeded", func(tb *focustest.TB) { require.OperationSucceeded(tb, result, 0) }},
		{"OperationResultCode", func(tb *focustest.TB) { require.OperationResultCode(tb, result, 0, "payment_success") }},
		{"ConsumedFeeWithin", func(tb *focustest.TB) { require.ConsumedFeeWithin(tb, result, 0) }},
		{"RefundFeeEqual", func(tb *focustest.TB) { require.RefundFeeEqual(tb, "bad", 1) }},
		{"SimulationResourcesWithin", func(tb *focustest.TB) { require.SimulationResourcesWithin(tb, "bad", 1, 1) }},
		{"EventEmitted", func(tb *focustest.TB) { require.EventEmitted(tb, "bad", focusEvent()) }},
		{"EventCount", func(tb *focustest.TB) { require.EventCount(tb, "bad", 1) }},
		{"EventsEqual", func(tb *focustest.TB) { require.EventsEqual(tb, "bad", []focus.Event{}) }},
		{"OperationEventEmitted", func(tb *focustest.TB) { require.OperationEventEmitted(tb, "bad", 0, focusEvent()) }},
		{"OperationEventCount", func(tb *focustest.TB) { require.OperationEventCount(tb, "bad", 0, 1) }},
		{"Payment", func(tb *focustest.TB) { require.Payment(tb, "bad", 0, "G", 1, "native") }},
		{"CreateAccount", func(tb *focustest.TB) { require.CreateAccount(tb, "bad", 0, "G", 1) }},
		{"ChangeTrust", func(tb *focustest.TB) { require.ChangeTrust(tb, "bad", 0, "native", 1) }},
		{"SorobanResources", func(tb *focustest.TB) { require.SorobanResources(tb, "bad", 1, 1, 1) }},
		{"ResourceFee", func(tb *focustest.TB) { require.ResourceFee(tb, "bad", 1) }},
		{"ReturnValue", func(tb *focustest.TB) { require.ReturnValue(tb, "bad", "x") }},
		{"ContractTrapped", func(tb *focustest.TB) { require.ContractTrapped(tb, "bad") }},
		{"ContractAuthValid", func(tb *focustest.TB) {
			require.ContractAuthValid(tb, env,
				"GCJNHFXJEQEY54NPKU4DBMT5WOBJUHMYSFBDAQF4OMTEGJN4BQU7ZST6", focus.ContractCall{})
		}},
		{"ContractCreatedAt", func(tb *focustest.TB) {
			require.ContractCreatedAt(tb, env, "CDLZFC3SYJYDZT7K67VZ75HPJVIEUVNIXF47ZG2FB2RMQQVU2HHGCYSC")
		}},
		{"ContractTrappedWith", func(tb *focustest.TB) {
			require.ContractTrappedWith(tb, "bad", "Error(Contract, #4)")
		}},
		{"EntryCreated", func(tb *focustest.TB) { require.EntryCreated(tb, "bad", "bad") }},
		{"EntryModified", func(tb *focustest.TB) { require.EntryModified(tb, "bad", "bad") }},
		{"EntryDeleted", func(tb *focustest.TB) { require.EntryDeleted(tb, "bad", "bad") }},
		{"BalanceChanged", func(tb *focustest.TB) { require.BalanceChanged(tb, "bad", "G", "native", 0) }},
		{"TrustlineModified", func(tb *focustest.TB) { require.TrustlineModified(tb, "bad", "G", "native", 0) }},
		{"SignersEqual", func(tb *focustest.TB) { require.SignersEqual(tb, "bad", "G", nil) }},
		{"ThresholdsEqual", func(tb *focustest.TB) { require.ThresholdsEqual(tb, "bad", "G", focus.Thresholds{}) }},
		{"HashSigner", func(tb *focustest.TB) { require.HashSigner(tb, "bad", [32]byte{}, 1) }},
		{"PreAuthTxSigner", func(tb *focustest.TB) { require.PreAuthTxSigner(tb, "bad", [32]byte{}, 1) }},
		{"TimeboundsValid", func(tb *focustest.TB) { require.TimeboundsValid(tb, env, 1, 2) }},
		{"LedgerboundsValid", func(tb *focustest.TB) { require.LedgerboundsValid(tb, env, 1, 0) }},
		{"TimeBounds", func(tb *focustest.TB) { require.TimeBounds(tb, env, 1, 2) }},
		{"TimeBoundsWindow", func(tb *focustest.TB) { require.TimeBoundsWindow(tb, env, time.Minute) }},
		{"NoTimeBounds", func(tb *focustest.TB) { require.NoTimeBounds(tb, "bad") }},
		{"LedgerBounds", func(tb *focustest.TB) { require.LedgerBounds(tb, env, 1, 0) }},
		{"MemoTextEqual", func(tb *focustest.TB) { require.MemoTextEqual(tb, env, "nope") }},
		{"MemoIDEqual", func(tb *focustest.TB) { require.MemoIDEqual(tb, env, 7) }},
		{"MemoHashEqual", func(tb *focustest.TB) { require.MemoHashEqual(tb, env, "00") }},
		{"MemoReturnEqual", func(tb *focustest.TB) { require.MemoReturnEqual(tb, env, "00") }},
		{"OperationSequence", func(tb *focustest.TB) {
			require.OperationSequence(tb, env, []xdr.OperationType{xdr.OperationTypeChangeTrust})
		}},
		{"SignaturesPresent", func(tb *focustest.TB) {
			require.SignaturesPresent(tb, env, "GCJNHFXJEQEY54NPKU4DBMT5WOBJUHMYSFBDAQF4OMTEGJN4BQU7ZST6")
		}},
		{"SignatureThreshold", func(tb *focustest.TB) {
			require.SignatureThreshold(tb, env, 1, "GCJNHFXJEQEY54NPKU4DBMT5WOBJUHMYSFBDAQF4OMTEGJN4BQU7ZST6")
		}},
		{"SignatureHints", func(tb *focustest.TB) {
			require.SignatureHints(tb, env, [4]byte{0xde, 0xad, 0xbe, 0xef})
		}},
		{"SignedBy", func(tb *focustest.TB) {
			require.SignedBy(tb, env, "GCJNHFXJEQEY54NPKU4DBMT5WOBJUHMYSFBDAQF4OMTEGJN4BQU7ZST6")
		}},
		{"ContractError", func(tb *focustest.TB) {
			require.ContractError(tb, "bad", xdr.ScErrorTypeSceContract, 4)
		}},
		{"MemoText", func(tb *focustest.TB) { require.MemoText(tb, env, "nope") }},
		{"MemoID", func(tb *focustest.TB) { require.MemoID(tb, env, 7) }},
		{"MemoHash", func(tb *focustest.TB) { require.MemoHash(tb, env, [32]byte{}) }},
		{"NoMemo", func(tb *focustest.TB) { require.NoMemo(tb, "bad") }},
		{"OperationSourceAccount", func(tb *focustest.TB) {
			require.OperationSourceAccount(tb, env, 0, "GWRONG")
		}},
		{"FeeBumpInner", func(tb *focustest.TB) {
			require.FeeBumpInner(tb, "bad", func(focus.Value) bool { return false })
		}},
		{"AssetTransfer", func(tb *focustest.TB) { require.AssetTransfer(tb, "bad", focus.TransferEvent{}) }},
		{"AssetEvents", func(tb *focustest.TB) { require.AssetEvents(tb, "bad", nil) }},
		{"FeeEvents", func(tb *focustest.TB) { require.FeeEvents(tb, "bad") }},
		{"NetFeeCharged", func(tb *focustest.TB) { require.NetFeeCharged(tb, "bad", 0) }},
		{"TTLExtended", func(tb *focustest.TB) { require.TTLExtended(tb, "bad", "bad", 1) }},
		{"TTLAtLeast", func(tb *focustest.TB) { require.TTLAtLeast(tb, "bad", "bad", 1) }},
		{"TTLExtendedBy", func(tb *focustest.TB) { require.TTLExtendedBy(tb, "bad", "bad", 1) }},
		{"EntryRestored", func(tb *focustest.TB) { require.EntryRestored(tb, "bad", "bad") }},
		{"NoEntriesRestored", func(tb *focustest.TB) { require.NoEntriesRestored(tb, "bad") }},
		{"RestoredTTL", func(tb *focustest.TB) { require.RestoredTTL(tb, "bad", "bad", 1) }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tb := focustest.New()
			tc.call(tb)

			if len(tb.Fatals) == 0 {
				t.Errorf("%s did not report fatally; require must stop the test", tc.name)
			}
			if len(tb.Errors) != 0 {
				t.Errorf("%s reported via Errorf; require must use Fatalf:\n%s",
					tc.name, strings.Join(tb.Errors, "\n"))
			}
		})
	}
}

// TestMirrorsStaySilentOnSuccess guards against a wrapper that fails
// unconditionally, which the test above would not catch.
func TestMirrorsStaySilentOnSuccess(t *testing.T) {
	t.Parallel()

	env := envelope(t, 100)

	tb := focustest.New()
	require.EnvelopeEqual(tb, env, env)
	require.Fee(tb, env, 100)
	require.Sequence(tb, env, 1)
	require.OperationCount(tb, env, 1)
	require.OperationTypes(tb, env, "payment")
	require.OperationSequence(tb, env, []xdr.OperationType{xdr.OperationTypePayment})
	require.TimeboundsValid(tb, env, 0, 0)
	require.Payment(tb, env, 0, "GAPB7YMUQ6MPQ23PTFDNBZP7HGGTZPI2DT5JJURUOIXNPLGHW2O3WYXZ", 100, "native")
	require.TimeBounds(tb, env, 0, 0)
	require.NoTimeBounds(tb, env)
	require.LedgerBounds(tb, env, 0, 0)

	if tb.Failed() {
		t.Errorf("a passing assertion reported a failure:\n%s", tb.Output())
	}
}

// TestMirrorsMarkThemselvesAsHelpers keeps go test pointing at the caller.
func TestMirrorsMarkThemselvesAsHelpers(t *testing.T) {
	t.Parallel()

	tb := focustest.New()
	env := envelope(t, 100)
	require.EnvelopeEqual(tb, env, env)

	if tb.Helpers == 0 {
		t.Error("require wrapper did not call TB.Helper")
	}
}

// TestMessagesMatchTheAssertPackage checks that only severity differs, not
// content — a divergence would mean two message formats to maintain.
func TestMessagesMatchTheAssertPackage(t *testing.T) {
	t.Parallel()

	env := envelope(t, 100)
	other := envelope(t, 200)

	tb := focustest.New()
	require.EnvelopeEqual(tb, env, other)

	msg := tb.Output()
	for _, want := range []string{"AssertEnvelopeEqual", "Body.PaymentOp.Amount", "0.0000100", "0.0000200"} {
		if !strings.Contains(msg, want) {
			t.Errorf("require lost %q from the message:\n%s", want, msg)
		}
	}
}

// TestGroupReportsEveryFailureBeforeStopping is the reason Group exists: a
// group of related field checks reports all of its mismatches in one run and
// then stops the test, so downstream logic never sees a value that failed a
// prerequisite.
func TestGroupReportsEveryFailureBeforeStopping(t *testing.T) {
	t.Parallel()

	env := envelope(t, 100)
	tb := focustest.New()

	require.Group(tb, func(g focus.TB) {
		focus.AssertFee(g, env, 999)
		focus.AssertSourceAccount(g, env, "GWRONG")
		focus.AssertOperationCount(g, env, 9)
		focus.AssertMemo(g, env, "text: invoice-42")
	})

	if got := tb.ErrorCount(); got != 4 {
		t.Errorf("Group reported %d errors, want 4; every assertion must be flushed:\n%s",
			got, tb.Output())
	}
	if !tb.FatalfCalled() {
		t.Error("Group did not stop the test after reporting its failures")
	}
	if fatal := tb.LastFatal(); fatal != "group assertions failed" {
		t.Errorf("Group fatal message = %q, want %q", fatal, "group assertions failed")
	}

	out := tb.Output()
	for _, want := range []string{"AssertFee", "AssertSourceAccount", "AssertOperationCount", "AssertMemo"} {
		if !strings.Contains(out, want) {
			t.Errorf("Group lost the %s failure:\n%s", want, out)
		}
	}
}

// TestGroupStaysSilentOnSuccess guards against a group that stops the test
// even when every assertion passed.
func TestGroupStaysSilentOnSuccess(t *testing.T) {
	t.Parallel()

	env := envelope(t, 100)
	tb := focustest.New()

	require.Group(tb, func(g focus.TB) {
		focus.AssertFee(g, env, 100)
		focus.AssertSourceAccount(g, env, "GCJNHFXJEQEY54NPKU4DBMT5WOBJUHMYSFBDAQF4OMTEGJN4BQU7ZST6")
		focus.AssertOperationCount(g, env, 1)
		focus.AssertNoMemo(g, env)
	})

	if tb.Failed() {
		t.Errorf("a passing group reported a failure:\n%s", tb.Output())
	}
}

// TestGroupPassesThroughTheTestName checks that the TB handed to the closure
// still behaves like the caller's test, apart from failure handling.
func TestGroupPassesThroughTheTestName(t *testing.T) {
	t.Parallel()

	tb := focustest.New()
	tb.TestName = "TestSomethingSpecific"

	var name string
	require.Group(tb, func(g focus.TB) { name = g.Name() })

	if name != tb.TestName {
		t.Errorf("group TB Name() = %q, want %q", name, tb.TestName)
	}
}

// focusEvent returns an empty matcher, used where an assertion only needs to
// be driven to its failure path.
func focusEvent() focus.Event { return focus.Event{} }
