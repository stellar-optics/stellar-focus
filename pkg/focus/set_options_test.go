package focus_test

import (
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

func u32(v uint32) *uint32  { return &v }
func strp(s string) *string { return &s }

// setOptionsOpValue builds a SetOptionsOp with the given optional fields.
func setOptionsOpValue(homeDomain *string, master, low, med, high *uint32, signer *xdr.Signer) xdr.Operation {
	op := &xdr.SetOptionsOp{}
	if homeDomain != nil {
		domain := xdr.String32(*homeDomain)
		op.HomeDomain = &domain
	}
	if master != nil {
		w := xdr.Uint32(*master)
		op.MasterWeight = &w
	}
	if low != nil {
		w := xdr.Uint32(*low)
		op.LowThreshold = &w
	}
	if med != nil {
		w := xdr.Uint32(*med)
		op.MedThreshold = &w
	}
	if high != nil {
		w := xdr.Uint32(*high)
		op.HighThreshold = &w
	}
	op.Signer = signer
	return xdr.Operation{Body: xdr.OperationBody{Type: xdr.OperationTypeSetOptions, SetOptionsOp: op}}
}

func TestAssertSetOptions_Operation(t *testing.T) {
	t.Parallel()

	t.Run("matches only the fields named", func(t *testing.T) {
		t.Parallel()
		op := setOptionsOpValue(strp("example.com"), u32(1), nil, nil, nil, nil)
		tb := focustest.New()
		if !focus.AssertSetOptions(tb, op, focus.SetOptionsWant{HomeDomain: strp("example.com")}) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("unset want fields are not checked", func(t *testing.T) {
		t.Parallel()
		op := setOptionsOpValue(strp("example.com"), nil, nil, nil, nil, nil)
		tb := focustest.New()
		// want carries no fields at all: nothing to check, so it passes
		// regardless of what the operation set.
		if !focus.AssertSetOptions(tb, op, focus.SetOptionsWant{}) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("home domain mismatch", func(t *testing.T) {
		t.Parallel()
		op := setOptionsOpValue(strp("example.com"), nil, nil, nil, nil, nil)
		tb := focustest.New()
		if focus.AssertSetOptions(tb, op, focus.SetOptionsWant{HomeDomain: strp("other.com")}) {
			t.Fatal("assertion passed with a different home domain")
		}
		if !strings.Contains(tb.Output(), `home domain is "example.com", want "other.com"`) {
			t.Errorf("message does not describe the mismatch:\n%s", tb.Output())
		}
	})

	t.Run("home domain unset in the operation", func(t *testing.T) {
		t.Parallel()
		op := setOptionsOpValue(nil, nil, nil, nil, nil, nil)
		tb := focustest.New()
		if focus.AssertSetOptions(tb, op, focus.SetOptionsWant{HomeDomain: strp("example.com")}) {
			t.Fatal("assertion passed when home domain was never set")
		}
		if !strings.Contains(tb.Output(), `home domain is unset, want "example.com"`) {
			t.Errorf("message does not describe the unset field:\n%s", tb.Output())
		}
	})

	t.Run("thresholds", func(t *testing.T) {
		t.Parallel()
		op := setOptionsOpValue(nil, u32(2), u32(3), u32(4), u32(5), nil)
		tb := focustest.New()
		if !focus.AssertSetOptions(tb, op, focus.SetOptionsWant{
			MasterWeight:  u32(2),
			LowThreshold:  u32(3),
			MedThreshold:  u32(4),
			HighThreshold: u32(5),
		}) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("multiple field mismatches are all reported", func(t *testing.T) {
		t.Parallel()
		op := setOptionsOpValue(strp("example.com"), u32(2), nil, nil, nil, nil)
		tb := focustest.New()
		if focus.AssertSetOptions(tb, op, focus.SetOptionsWant{
			HomeDomain:   strp("other.com"),
			MasterWeight: u32(9),
		}) {
			t.Fatal("assertion passed with mismatches")
		}
		for _, want := range []string{
			`home domain is "example.com", want "other.com"`,
			"master weight is 2, want 9",
		} {
			if !strings.Contains(tb.Output(), want) {
				t.Errorf("message does not contain %q:\n%s", want, tb.Output())
			}
		}
	})

	t.Run("signer added", func(t *testing.T) {
		t.Parallel()
		signer := signerValue(t, testDest, 3)
		op := setOptionsOpValue(nil, nil, nil, nil, nil, &signer)
		tb := focustest.New()
		if !focus.AssertSetOptions(tb, op, focus.SetOptionsWant{
			Signers: map[string]uint32{testDest: 3},
		}) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("signer removed (weight 0)", func(t *testing.T) {
		t.Parallel()
		signer := signerValue(t, testDest, 0)
		op := setOptionsOpValue(nil, nil, nil, nil, nil, &signer)
		tb := focustest.New()
		if !focus.AssertSetOptions(tb, op, focus.SetOptionsWant{
			Signers: map[string]uint32{testDest: 0},
		}) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("signer weight mismatch", func(t *testing.T) {
		t.Parallel()
		signer := signerValue(t, testDest, 3)
		op := setOptionsOpValue(nil, nil, nil, nil, nil, &signer)
		tb := focustest.New()
		if focus.AssertSetOptions(tb, op, focus.SetOptionsWant{
			Signers: map[string]uint32{testDest: 5},
		}) {
			t.Fatal("assertion passed with a different signer weight")
		}
		if !strings.Contains(tb.Output(), "weight is 3, want 5") {
			t.Errorf("message does not describe the mismatch:\n%s", tb.Output())
		}
	})

	t.Run("unnamed signers are not checked", func(t *testing.T) {
		t.Parallel()
		signer := signerValue(t, testIssuer, 7)
		op := setOptionsOpValue(nil, nil, nil, nil, nil, &signer)
		tb := focustest.New()
		// want names a signer other than the one the operation carries, but
		// Signers in want only contains that other signer, so testIssuer's
		// signer is never checked.
		if !focus.AssertSetOptions(tb, op, focus.SetOptionsWant{}) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("rejects a non-SetOptions operation", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertSetOptions(tb, xdr.Operation{
			Body: xdr.OperationBody{Type: xdr.OperationTypePayment},
		}, focus.SetOptionsWant{HomeDomain: strp("example.com")}) {
			t.Fatal("assertion passed for a payment operation")
		}
		if !strings.Contains(tb.Output(), "want SetOptions") {
			t.Errorf("message does not identify the expected operation:\n%s", tb.Output())
		}
	})
}

func TestAssertSetOptions_AccountEntry(t *testing.T) {
	t.Parallel()

	thresholds := xdr.NewThreshold(1, 2, 3, 4)
	entry := accountEntryValue(t, testSource, 100, thresholds, signerValue(t, testDest, 5))
	account := entry.Data.Account
	account.HomeDomain = xdr.String32("example.com")

	t.Run("matches every field at once", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if !focus.AssertSetOptions(tb, *account, focus.SetOptionsWant{
			HomeDomain:    strp("example.com"),
			MasterWeight:  u32(1),
			LowThreshold:  u32(2),
			MedThreshold:  u32(3),
			HighThreshold: u32(4),
			Signers:       map[string]uint32{testDest: 5},
		}) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("via a ledger entry", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		le := xdr.LedgerEntry{Data: xdr.LedgerEntryData{Type: xdr.LedgerEntryTypeAccount, Account: account}}
		if !focus.AssertSetOptions(tb, le, focus.SetOptionsWant{HomeDomain: strp("example.com")}) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("via transaction meta", func(t *testing.T) {
		t.Parallel()
		le := xdr.LedgerEntry{Data: xdr.LedgerEntryData{Type: xdr.LedgerEntryTypeAccount, Account: account}}
		meta := metaV2(t, []xdr.LedgerEntryChange{updatedChange(le)})
		tb := focustest.New()
		if !focus.AssertSetOptions(tb, meta, focus.SetOptionsWant{
			MasterWeight: u32(1),
			Signers:      map[string]uint32{testDest: 5},
		}) {
			t.Errorf("assertion failed unexpectedly:\n%s", tb.Output())
		}
	})

	t.Run("rejects a non-account ledger entry", func(t *testing.T) {
		t.Parallel()
		tb := focustest.New()
		if focus.AssertSetOptions(tb, trustlineEntryValue(t, 10, 100), focus.SetOptionsWant{HomeDomain: strp("x")}) {
			t.Fatal("assertion passed for a trustline entry")
		}
		if !strings.Contains(tb.Output(), "want Account") {
			t.Errorf("message does not identify the expected entry type:\n%s", tb.Output())
		}
	})
}
