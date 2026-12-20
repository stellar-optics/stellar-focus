// Package a is analysistest fixture data for focuslint, not real code.
package a

import focus "github.com/stellar-optics/stellar-focus/pkg/focus"

type fakeTB interface {
	Helper()
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
}

func ignoredReturn(t focus.TB, v focus.Value) {
	_ = focus.AssertSucceeded(t, v) // want `result of focus.AssertSucceeded is explicitly discarded`
}

func bareIgnoredReturnIsFine(t focus.TB, v focus.Value) {
	focus.AssertSucceeded(t, v)
}

func okReturn(t focus.TB, v focus.Value) bool {
	return focus.AssertSucceeded(t, v)
}

func okChecked(t focus.TB, v focus.Value) {
	if !focus.AssertSucceeded(t, v) {
		return
	}
}

const rawSecret = "SBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB" // want `is shaped like a Stellar secret seed`

const notASecret = "hello world, this is just a string"

func missingHelper(t fakeTB) {
	t.Fatalf("boom") // want `reports a test failure through t but never calls t.Helper`
}

func hasHelper(t fakeTB) {
	t.Helper()
	t.Fatalf("boom")
}

func parallelFirst(t interface{ Parallel() }) {
	t.Parallel()
}

func parallelLate(t interface{ Parallel() }) {
	x := 1
	_ = x
	t.Parallel() // want `Parallel is called after 2 earlier statement\(s\)`
}
