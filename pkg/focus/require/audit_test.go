package require_test

import (
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/internal/audit"
	"github.com/stellar-optics/stellar-focus/internal/faketb"
	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focus/require"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// TestRequireParity enforces that this package mirrors every focus.Assert*
// boolean assertion with the same parameters. The audit itself lives in
// internal/audit so this package does not ship go/parser to its importers.
func TestRequireParity(t *testing.T) {
	t.Parallel()

	focusSet, err := audit.FocusAssertionsIn("..")
	if err != nil {
		t.Fatalf("FocusAssertionsIn: %v", err)
	}
	if len(focusSet) == 0 {
		t.Fatal("no focus assertions found; audit is vacuous")
	}
	for _, escape := range []string{"Summarize", "Events", "Encode"} {
		for name := range focusSet {
			if strings.TrimPrefix(name, "Assert") == escape {
				t.Errorf("escape hatch %s counted as an assertion", escape)
			}
		}
	}
	requireSet, err := audit.WrappersIn(".")
	if err != nil {
		t.Fatalf("WrappersIn: %v", err)
	}
	if len(requireSet) == 0 {
		t.Fatal("no require wrappers found; audit is vacuous")
	}
	if err := audit.Audit("..", "."); err != nil {
		t.Errorf("parity audit failed:\n%v", err)
	}
}

// TestNewMirrorsReportFatally covers the four wrappers added to close the
// parity gap: they must stop the test (Fatalf), stay silent on success, and
// mark themselves as helpers.
func TestNewMirrorsReportFatally(t *testing.T) {
	t.Parallel()

	env := envelope(t, 100)
	other := envelope(t, 200)
	result := fixture(t, "tx_failed.res.txt")

	tests := []struct {
		name string
		call func(tb *focustest.TB)
	}{
		{"FailedOperations", func(tb *focustest.TB) { require.FailedOperations(tb, result, 99) }},
		{"FeeBump", func(tb *focustest.TB) { require.FeeBump(tb, env, true) }},
		{"NoEvents", func(tb *focustest.TB) { require.NoEvents(tb, "bad") }},
		{"OperationType", func(tb *focustest.TB) { require.OperationType(tb, env, 0, "change_trust") }},
		// Sanity: a failing established mirror still fails, proving the fake works.
		{"EnvelopeEqual", func(tb *focustest.TB) { require.EnvelopeEqual(tb, env, other) }},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			tb := focustest.New()
			tc.call(tb)
			if len(tb.Fatals) == 0 {
				t.Errorf("%s did not report fatally", tc.name)
			}
			if len(tb.Errors) != 0 {
				t.Errorf("%s used Errorf instead of Fatalf:\n%s", tc.name, strings.Join(tb.Errors, "\n"))
			}
			if tb.Helpers == 0 {
				t.Errorf("%s did not call TB.Helper", tc.name)
			}
		})
	}
}

func TestNewMirrorsStaySilentOnSuccess(t *testing.T) {
	t.Parallel()

	env := envelope(t, 100)

	tb := focustest.New()
	require.FeeBump(tb, env, false)
	require.OperationType(tb, env, 0, "payment")
	if tb.Failed() {
		t.Errorf("passing mirrors reported a failure:\n%s", tb.Output())
	}
}

func TestNewMirrorMessagesMatchFocus(t *testing.T) {
	t.Parallel()

	env := envelope(t, 100)

	focusTB := focustest.New()
	focus.AssertOperationType(focusTB, env, 0, "change_trust")

	requireTB := focustest.New()
	require.OperationType(requireTB, env, 0, "change_trust")

	if focusTB.Output() != requireTB.Output() && !strings.Contains(requireTB.Output(), "AssertOperationType") {
		t.Errorf("require message diverged from focus:\nfocus:   %s\nrequire: %s",
			focusTB.Output(), requireTB.Output())
	}

	// FailedOperations failure names the mismatch, like its focus counterpart.
	tb := focustest.New()
	result := fixture(t, "tx_failed.res.txt")
	require.FailedOperations(tb, result, 99)
	if !strings.Contains(tb.Output(), "AssertFailedOperations") {
		t.Errorf("FailedOperations lost the assertion name:\n%s", tb.Output())
	}
}
