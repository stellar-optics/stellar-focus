package focus_test

import (
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focus/require"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// TestAssertFeeSourceAccount pins the distinction issue #305's guide is
// built on: the fee source is the outer envelope's payer, while
// AssertSourceAccount reads through to the inner transaction's source.
func TestAssertFeeSourceAccount(t *testing.T) {
	t.Parallel()

	// feeBumpEnvelopeValue wraps with testDest as fee source; the inner
	// transaction is sourced from testSource.
	feeBump := feeBumpEnvelopeValue(t, envelopeValue(t, paymentOp(t, 100)), nil, nil)

	t.Run("fee payer matches", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if !focus.AssertFeeSourceAccount(tb, feeBump, testDest) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
		require.FeeSourceAccount(t, feeBump, testDest)
		// And the inner source is a different account, read through.
		if !focus.AssertSourceAccount(tb, feeBump, testSource) {
			t.Errorf("inner source assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("inner source is not the fee source", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertFeeSourceAccount(tb, feeBump, testSource) {
			t.Fatal("assertion passed with the inner source as fee source")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		if !strings.Contains(msg, "fee source account") {
			t.Errorf("message does not name the fee source account:\n%s", msg)
		}
	})

	t.Run("not fee-bumped says so", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertFeeSourceAccount(tb, envelopeValue(t, paymentOp(t, 100)), testDest) {
			t.Fatal("assertion passed for a transaction with no fee bump")
		}
		msg, err := tb.Message()
		if err != nil {
			t.Fatalf("%v", err)
		}
		for _, want := range []string{"not fee-bumped", "AssertSourceAccount"} {
			if !strings.Contains(msg, want) {
				t.Errorf("message does not contain %q:\n%s", want, msg)
			}
		}
	})

	t.Run("unreadable envelope fails", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertFeeSourceAccount(tb, "not-xdr", testDest) {
			t.Fatal("assertion passed for unreadable input")
		}
		if !strings.Contains(tb.Output(), "could not be read") {
			t.Errorf("message did not report unreadable input:\n%s", tb.Output())
		}
	})
}

// TestAssertFeeBumpFee pins the outer bid against the inner one:
// feeBumpEnvelopeValue bids 200 outside and 100 inside (one operation).
func TestAssertFeeBumpFee(t *testing.T) {
	t.Parallel()

	feeBump := feeBumpEnvelopeValue(t, envelopeValue(t, paymentOp(t, 100)), nil, nil)

	t.Run("outer bid matches", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if !focus.AssertFeeBumpFee(tb, feeBump, 200) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
		require.FeeBumpFee(t, feeBump, 200)
		// AssertFee reads through to the inner bid.
		if !focus.AssertFee(tb, feeBump, 100) {
			t.Errorf("inner fee assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("inner bid is not the outer bid", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertFeeBumpFee(tb, feeBump, 100) {
			t.Fatal("assertion passed with the inner bid as the outer bid")
		}
		if !strings.Contains(tb.Output(), "outer fee bid is") {
			t.Errorf("message does not name the outer fee bid:\n%s", tb.Output())
		}
	})

	t.Run("not fee-bumped says so", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertFeeBumpFee(tb, envelopeValue(t, paymentOp(t, 100)), 200) {
			t.Fatal("assertion passed for a transaction with no fee bump")
		}
		for _, want := range []string{"not fee-bumped", "AssertFee"} {
			if !strings.Contains(tb.Output(), want) {
				t.Errorf("message does not contain %q:\n%s", want, tb.Output())
			}
		}
	})
}
