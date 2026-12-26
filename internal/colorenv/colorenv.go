// Package colorenv centralises the environment-variable rules that decide
// whether ANSI colour output is appropriate, so every writer in this module
// (pkg/focus and pkg/golden included) agrees on the same answer for the same
// environment.
//
// It follows https://no-color.org: NO_COLOR disables colour whenever it is
// set to a non-empty value (empty and unset are both "not set", matching the
// spec, unlike a bare presence check). FORCE_COLOR and CLICOLOR_FORCE -- the
// de facto opt-back-in variables used by many CLI tools and CI systems that
// render ANSI -- take priority over NO_COLOR and a non-terminal writer when
// set to a non-empty value, so CI logs can opt in to colour explicitly.
package colorenv

import (
	"os"
	"strings"
)

// Enabled reports whether colour output should be used.
//
// mode is one of "auto", "always" or "never" (case-insensitive, leading/
// trailing space trimmed); any other value is treated as "never". isTerminal
// is consulted only for "auto", and should report whether the destination is
// an interactive terminal; pass true for contexts with no writer to inspect
// (for example, a failure string that may be printed or captured either
// way), matching this package's previous default behavior there.
func Enabled(mode string, isTerminal bool) bool {
	switch normalizeMode(mode) {
	case "always":
		return true
	case "auto":
		return autoEnabled(isTerminal)
	default:
		return false
	}
}

func normalizeMode(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case "always", "never", "auto":
		return strings.ToLower(strings.TrimSpace(mode))
	default:
		return "never"
	}
}

func autoEnabled(isTerminal bool) bool {
	if nonEmpty("FORCE_COLOR") || nonEmpty("CLICOLOR_FORCE") {
		return true
	}
	if nonEmpty("NO_COLOR") {
		return false
	}
	if os.Getenv("TERM") == "dumb" {
		return false
	}
	return isTerminal
}

func nonEmpty(name string) bool {
	return os.Getenv(name) != ""
}
