package colorenv_test

import (
	"testing"

	"github.com/stellar-optics/stellar-focus/internal/colorenv"
)

func TestEnabled(t *testing.T) {
	tests := []struct {
		name       string
		mode       string
		isTerminal bool
		noColor    string
		forceColor string
		clicolor   string
		term       string
		want       bool
	}{
		{name: "always ignores everything", mode: "always", isTerminal: false, noColor: "1", want: true},
		{name: "never ignores everything", mode: "never", isTerminal: true, forceColor: "1", want: false},
		{name: "unknown mode treated as never", mode: "bogus", isTerminal: true, want: false},
		{name: "empty mode treated as never", mode: "", isTerminal: true, want: false},

		{name: "auto terminal no overrides", mode: "auto", isTerminal: true, want: true},
		{name: "auto non-terminal no overrides", mode: "auto", isTerminal: false, want: false},

		{name: "auto NO_COLOR empty string does not disable", mode: "auto", isTerminal: true, noColor: "", want: true},
		{name: "auto NO_COLOR non-empty disables", mode: "auto", isTerminal: true, noColor: "1", want: false},
		{name: "auto NO_COLOR disables even on terminal", mode: "auto", isTerminal: true, noColor: "anything", want: false},

		{name: "auto TERM dumb disables", mode: "auto", isTerminal: true, term: "dumb", want: false},

		{name: "auto FORCE_COLOR overrides NO_COLOR", mode: "auto", isTerminal: false, noColor: "1", forceColor: "1", want: true},
		{name: "auto FORCE_COLOR overrides non-terminal", mode: "auto", isTerminal: false, forceColor: "1", want: true},
		{name: "auto CLICOLOR_FORCE overrides NO_COLOR", mode: "auto", isTerminal: false, noColor: "1", clicolor: "1", want: true},
		{name: "auto CLICOLOR_FORCE overrides non-terminal", mode: "auto", isTerminal: false, clicolor: "1", want: true},
		{name: "auto empty FORCE_COLOR does not override", mode: "auto", isTerminal: false, forceColor: "", want: false},

		{name: "mode case-insensitive and trimmed", mode: " ALWAYS ", isTerminal: false, want: true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", tc.noColor)
			t.Setenv("FORCE_COLOR", tc.forceColor)
			t.Setenv("CLICOLOR_FORCE", tc.clicolor)
			t.Setenv("TERM", tc.term)

			if got := colorenv.Enabled(tc.mode, tc.isTerminal); got != tc.want {
				t.Errorf("Enabled(%q, %v) = %v, want %v", tc.mode, tc.isTerminal, got, tc.want)
			}
		})
	}
}
