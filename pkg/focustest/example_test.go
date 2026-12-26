package focustest_test

import (
	"fmt"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// checkPositive is a small assertion helper that reports through focus.TB,
// the same way the assertions in pkg/focus do.
func checkPositive(tb focus.TB, value int) {
	tb.Helper()
	if value <= 0 {
		tb.Errorf("value must be positive, got %d", value)
	}
}

// ExampleTB shows how to record what an assertion reports and assert on its
// message, without a *testing.T in hand.
func ExampleTB() {
	tb := focustest.New()
	checkPositive(tb, 0)

	msg, err := tb.Message()
	fmt.Println(msg, err)
	fmt.Println(tb.ErrorCount(), tb.Failed())

	// Output:
	// value must be positive, got 0 <nil>
	// 1 true
}
