package golden_test

import (
	"path/filepath"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/focustest"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// TestGoldenAssertionsCanFail checks that the exported golden assertions
// report failure on a known-failing input instead of passing unconditionally.
func TestGoldenAssertionsCanFail(t *testing.T) {
	env := buildEnvelope(t, 100)
	dir := t.TempDir()

	path := filepath.Join(dir, "stored.golden.json")
	fixture, err := golden.Build(buildEnvelope(t, 100), "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := golden.Save(path, fixture); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		fn   func(tb *focustest.TB) bool
	}{
		{"Assert missing fixture", func(tb *focustest.TB) bool {
			return golden.New(tb, golden.WithDir(dir)).Assert("absent", env)
		}},
		{"Assert mismatched fixture", func(tb *focustest.TB) bool {
			return golden.New(tb, golden.WithDir(dir)).Assert("stored", buildEnvelope(t, 200))
		}},
		{"Require missing fixture", func(tb *focustest.TB) bool {
			return golden.New(tb, golden.WithDir(dir)).Require("absent", env)
		}},
		{"AssertAll with mismatch", func(tb *focustest.TB) bool {
			return golden.New(tb, golden.WithDir(dir)).AssertAll([]golden.Case{{
				Name: "stored", Value: buildEnvelope(t, 200),
			}})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tb := focustest.New()
			if tc.fn(tb) {
				t.Fatalf("%s returned true", tc.name)
			}
			if !tb.Failed() {
				t.Fatalf("%s returned false without reporting a failure", tc.name)
			}
		})
	}
}
