// Package focus is a minimal stand-in for the real package focus, used only
// so focuslint's analysistest fixtures can import a package at the same
// path the real analyzer looks for.
package focus

type TB interface {
	Helper()
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
}

type Value = any

func AssertSucceeded(t TB, result Value) bool { return true }
