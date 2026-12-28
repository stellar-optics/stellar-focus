package focus_test

import (
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

// TestTestAccountDeterministic locks in golden values: a change to the
// derivation would silently invalidate every fixture built with
// TestAccount, so the values below must only ever be extended, never edited.
func TestTestAccountDeterministic(t *testing.T) {
	cases := []struct {
		name    string
		address string
	}{
		{"alice", "GDBSGRRUDTVGBGH76CR7ISBXQNI3YBMIQJE4RXZZHRSRORZSDSYBWFVX"},
		{"bob", "GAHKSDWDSFYTZMRFYOXBF7MYDZW5GRU4XCBM7F3F42C6LA65AMGQEG7U"},
	}

	for _, c := range cases {
		got := focus.TestAccount(c.name).Address()
		if got != c.address {
			t.Errorf("TestAccount(%q).Address() = %s, want %s (golden value; if this is an intentional derivation change, update the golden value, not the derivation silently)",
				c.name, got, c.address)
		}
	}
}

func TestTestAccountSameNameSameKey(t *testing.T) {
	a := focus.TestAccount("carol")
	b := focus.TestAccount("carol")
	if a.Address() != b.Address() {
		t.Fatalf("TestAccount(%q) is not stable across calls: %s != %s", "carol", a.Address(), b.Address())
	}
	if a.Seed() != b.Seed() {
		t.Fatalf("TestAccount(%q) secret seed is not stable across calls", "carol")
	}
}

func TestTestAccountDifferentNamesDifferentKeys(t *testing.T) {
	a := focus.TestAccount("dave")
	b := focus.TestAccount("erin")
	if a.Address() == b.Address() {
		t.Fatalf("TestAccount(%q) and TestAccount(%q) produced the same address", "dave", "erin")
	}
}

func TestTestAccountAddressMatchesTestAccount(t *testing.T) {
	want := focus.TestAccount("frank").Address()
	got := focus.TestAccountAddress("frank")
	if got != want {
		t.Fatalf("TestAccountAddress(%q) = %s, want %s", "frank", got, want)
	}
}
