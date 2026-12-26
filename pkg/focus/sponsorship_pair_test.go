package focus_test

import (
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

func beginSponsoring(tb testing.TB, source, sponsored string) xdr.Operation {
	tb.Helper()
	srcMux := mustMuxed(tb, source)
	return xdr.Operation{
		SourceAccount: &srcMux,
		Body: xdr.OperationBody{
			Type: xdr.OperationTypeBeginSponsoringFutureReserves,
			BeginSponsoringFutureReservesOp: &xdr.BeginSponsoringFutureReservesOp{
				SponsoredId: mustAccountID(tb, sponsored),
			},
		},
	}
}

func endSponsoring(tb testing.TB, source string) xdr.Operation {
	tb.Helper()
	srcMux := mustMuxed(tb, source)
	return xdr.Operation{
		SourceAccount: &srcMux,
		Body:          xdr.OperationBody{Type: xdr.OperationTypeEndSponsoringFutureReserves},
	}
}

func TestAssertSponsoringPair_Valid(t *testing.T) {
	ops := []xdr.Operation{
		beginSponsoring(t, testSource, testDest),
		paymentOp(t, 100),
		endSponsoring(t, testSource),
	}
	if !focus.AssertSponsoringPair(t, ops, "", testSource, testDest, []int{1}) {
		t.Fatal("expected the pair to be accepted")
	}
}

func TestAssertSponsoringPair_UnmatchedBegin(t *testing.T) {
	ops := []xdr.Operation{
		beginSponsoring(t, testSource, testDest),
		paymentOp(t, 100),
	}
	rec := focustest.New()
	if focus.AssertSponsoringPair(rec, ops, "", testSource, testDest, nil) {
		t.Fatal("expected failure on an unmatched Begin")
	}
	if !rec.Failed() {
		t.Fatal("expected an error to be recorded")
	}
}

func TestAssertSponsoringPair_UnmatchedEnd(t *testing.T) {
	ops := []xdr.Operation{
		paymentOp(t, 100),
		endSponsoring(t, testSource),
	}
	rec := focustest.New()
	if focus.AssertSponsoringPair(rec, ops, "", testSource, testDest, nil) {
		t.Fatal("expected failure on an unmatched End")
	}
	if !rec.Failed() {
		t.Fatal("expected an error to be recorded")
	}
}

func TestAssertSponsoringPair_MismatchedSponsor(t *testing.T) {
	ops := []xdr.Operation{
		beginSponsoring(t, testSource, testDest),
		paymentOp(t, 100),
		endSponsoring(t, testSource),
	}
	rec := focustest.New()
	if focus.AssertSponsoringPair(rec, ops, "", testDest, testDest, nil) {
		t.Fatal("expected failure on a mismatched sponsor")
	}
	if !rec.Failed() {
		t.Fatal("expected an error to be recorded")
	}
}

func TestAssertSponsoringPair_NestedValid(t *testing.T) {
	ops := []xdr.Operation{
		beginSponsoring(t, testSource, testDest), // 0 outer begin
		beginSponsoring(t, testDest, testIssuer), // 1 inner begin
		paymentOp(t, 100),                        // 2 inner enclosed
		endSponsoring(t, testDest),               // 3 inner end
		endSponsoring(t, testSource),             // 4 outer end
	}
	if !focus.AssertSponsoringPair(t, ops, "", testSource, testDest, []int{1, 2, 3}) {
		t.Fatal("expected the outer pair to be accepted")
	}
	if !focus.AssertSponsoringPair(t, ops, "", testDest, testIssuer, []int{2}) {
		t.Fatal("expected the inner pair to be accepted")
	}
}

func TestAssertSponsoringPair_UnbalancedInterleaved(t *testing.T) {
	// Begin, Begin, End, End would be balanced (nested); this is an End
	// before its Begin is closed, i.e. a genuinely unbalanced sequence: two
	// Begins followed by only one End leaves one Begin unmatched.
	ops := []xdr.Operation{
		beginSponsoring(t, testSource, testDest),
		beginSponsoring(t, testDest, testIssuer),
		endSponsoring(t, testDest),
	}
	rec := focustest.New()
	if focus.AssertSponsoringPair(rec, ops, "", testSource, testDest, nil) {
		t.Fatal("expected failure on an unbalanced sequence")
	}
	if !rec.Failed() {
		t.Fatal("expected an error to be recorded")
	}
}
