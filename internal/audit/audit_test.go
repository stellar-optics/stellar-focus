package audit_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/internal/audit"
)

func TestExpectedRequireName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		in, want string
	}{
		{"AssertEnvelopeEqual", "EnvelopeEqual"},
		{"AssertFee", "Fee"},
		{"AssertNoEvents", "NoEvents"},
		{"Assert", ""},
		{"EnvelopeEqual", ""},
		{"", ""},
	}
	for _, tc := range tests {
		t.Run(tc.in, func(t *testing.T) {
			t.Parallel()
			if got := audit.ExpectedRequireName(tc.in); got != tc.want {
				t.Errorf("ExpectedRequireName(%q) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
}

func TestMissingAndExtraMirrorsLogic(t *testing.T) {
	t.Parallel()

	focusSet := map[string]audit.FuncSig{
		"AssertFee":           {Name: "AssertFee"},
		"AssertNoEvents":      {Name: "AssertNoEvents"},
		"AssertOperationType": {Name: "AssertOperationType"},
	}
	requireSet := map[string]audit.FuncSig{
		"Fee":   {Name: "Fee"},
		"Extra": {Name: "Extra"},
	}

	missing := audit.MissingMirrors(focusSet, requireSet)
	if len(missing) != 2 {
		t.Fatalf("MissingMirrors = %v, want 2 entries", missing)
	}
	joined := strings.Join(missing, "\n")
	for _, want := range []string{"AssertNoEvents -> NoEvents", "AssertOperationType -> OperationType"} {
		if !strings.Contains(joined, want) {
			t.Errorf("MissingMirrors missing %q in %v", want, missing)
		}
	}

	extra := audit.ExtraMirrors(focusSet, requireSet)
	if len(extra) != 1 || extra[0] != "Extra" {
		t.Errorf("ExtraMirrors = %v, want [Extra]", extra)
	}
}

func TestAuditDetectsDrift(t *testing.T) {
	t.Parallel()

	write := func(dir, name, src string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(src), 0o600); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}

	t.Run("missing mirror", func(t *testing.T) {
		t.Parallel()
		focusDir := t.TempDir()
		requireDir := t.TempDir()
		write(focusDir, "a.go", "package focus\nfunc AssertFoo(t TB, v Value) bool { return true }\n")
		write(requireDir, "r.go", "package require\nfunc Bar(t TB) {}\n")
		if err := audit.Audit(focusDir, requireDir); err == nil {
			t.Fatal("Audit passed despite a missing mirror")
		} else if !strings.Contains(err.Error(), "missing mirror") || !strings.Contains(err.Error(), "AssertFoo") {
			t.Errorf("audit error does not name the missing mirror:\n%v", err)
		}
	})

	t.Run("extra mirror", func(t *testing.T) {
		t.Parallel()
		focusDir := t.TempDir()
		requireDir := t.TempDir()
		write(focusDir, "a.go", "package focus\nfunc AssertFoo(t TB, v Value) bool { return true }\n")
		write(requireDir, "r.go", "package require\nfunc Foo(t TB, v Value) {}\nfunc Orphan(t TB) {}\n")
		if err := audit.Audit(focusDir, requireDir); err == nil {
			t.Fatal("Audit passed despite an extra mirror")
		} else if !strings.Contains(err.Error(), "extra mirror") || !strings.Contains(err.Error(), "Orphan") {
			t.Errorf("audit error does not name the extra mirror:\n%v", err)
		}
	})

	t.Run("signature mismatch", func(t *testing.T) {
		t.Parallel()
		focusDir := t.TempDir()
		requireDir := t.TempDir()
		write(focusDir, "a.go", "package focus\nfunc AssertFoo(t TB, v Value, n int, m map[string]uint32, s *string, xs ...int) bool { return true }\n")
		write(requireDir, "r.go", "package require\nfunc Foo(t TB, v Value) {}\n")
		if err := audit.Audit(focusDir, requireDir); err == nil {
			t.Fatal("Audit passed despite a signature mismatch")
		} else if !strings.Contains(err.Error(), "signature mismatch") {
			t.Errorf("audit error does not mention signature:\n%v", err)
		}
	})

	t.Run("variadic mismatch", func(t *testing.T) {
		t.Parallel()
		focusDir := t.TempDir()
		requireDir := t.TempDir()
		write(focusDir, "a.go", "package focus\nfunc AssertFoo(t TB, xs ...int) bool { return true }\n")
		write(requireDir, "r.go", "package require\nfunc Foo(t TB, xs []int) {}\n")
		if err := audit.Audit(focusDir, requireDir); err == nil {
			t.Fatal("Audit passed despite a variadic mismatch")
		} else if !strings.Contains(err.Error(), "variadic") {
			t.Errorf("audit error does not mention variadic:\n%v", err)
		}
	})

	t.Run("unreadable dir", func(t *testing.T) {
		t.Parallel()
		if err := audit.Audit(filepath.Join(t.TempDir(), "nope"), "."); err == nil {
			t.Fatal("Audit passed for a missing focus dir")
		}
	})
}

// TestFocusAssertionsInSkipsNonAssertions guards the audit's filter: only
// Assert* booleans count, so helpers and escape hatches never demand mirrors.
func TestFocusAssertionsInSkipsNonAssertions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	src := `package focus
func AssertGood(t TB, v Value) bool { return true }
func Summarize(t TB, v Value) *int { return nil }
func Encode(v Value) string { return "" }
func helper() {}
func AssertNoBool(t TB, v Value) {}
`
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatalf("writing fixture: %v", err)
	}
	got, err := audit.FocusAssertionsIn(dir)
	if err != nil {
		t.Fatalf("FocusAssertionsIn: %v", err)
	}
	if len(got) != 1 || got["AssertGood"].Name != "AssertGood" {
		t.Errorf("FocusAssertionsIn = %v, want only AssertGood", got)
	}
}

// TestAuditHandlesExoticSignatures exercises every type renderer in the
// audit so future signature forms do not silently compare as unequal.
func TestAuditHandlesExoticSignatures(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	focusSrc := `package focus
func AssertExotic(t TB, fn func(int) bool, ch chan int, iface interface{}, anything any, arr [4]byte, m map[string]uint32) bool { return true }
`
	requireSrc := `package require
func Exotic(t TB, fn func(int) bool, ch chan int, iface interface{}, anything any, arr [4]byte, m map[string]uint32) {}
`
	if err := os.WriteFile(filepath.Join(dir, "focus.go"), []byte(focusSrc), 0o600); err != nil {
		t.Fatalf("writing focus fixture: %v", err)
	}
	requireDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(requireDir, "audit.go"), []byte(requireSrc), 0o600); err != nil {
		t.Fatalf("writing require fixture: %v", err)
	}
	// interface{} and any must compare equal after normalisation.
	if err := audit.Audit(dir, requireDir); err != nil {
		t.Errorf("audit rejected equivalent exotic signatures:\n%v", err)
	}

	focusSet, err := audit.FocusAssertionsIn(dir)
	if err != nil {
		t.Fatalf("FocusAssertionsIn: %v", err)
	}
	sig, ok := focusSet["AssertExotic"]
	if !ok {
		t.Fatal("AssertExotic not found")
	}
	if len(sig.Params) != 7 {
		t.Errorf("AssertExotic params = %v, want 7", sig.Params)
	}
}

func TestGoldenParityComparesAssertMethods(t *testing.T) {
	t.Parallel()
	write := func(dir, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}
	const goldenSrc = `package golden
type Golden struct{}
type Case struct{}
func (g *Golden) Assert(name string, actual focus.Value) bool { return true }
func (g *Golden) AssertAll(cases []Case) bool { return true }
func (g *Golden) Require(name string, actual focus.Value) bool { return true }
func (g *Golden) Path(name string) string { return "" }
func (g *Golden) AssertLater() {}
func Load(path string) error { return nil }
`
	cases := []struct {
		name, require, want string
	}{
		{"parity", `package require
type Golden struct{}
func (g *Golden) Assert(name string, actual focus.Value) bool { return true }
func (g *Golden) AssertAll(cases []golden.Case) bool { return true }
func (g *Golden) Path(name string) string { return "" }
func Assert(t focus.TB, name string, actual focus.Value) {}
`, ""},
		{"missing", `package require
type Golden struct{}
func (g *Golden) Assert(name string, actual focus.Value) bool { return true }
`, "missing mirror AssertAll -> AssertAll"},
		{"extra", `package require
type Golden struct{}
func (g *Golden) Assert(name string, actual focus.Value) bool { return true }
func (g *Golden) AssertAll(cases []golden.Case) bool { return true }
func (g *Golden) AssertOrphan() bool { return true }
`, "extra mirror without an assertion: AssertOrphan"},
		{"mismatch", `package require
type Golden struct{}
func (g *Golden) Assert(name string) bool { return true }
func (g *Golden) AssertAll(cases []golden.Case) bool { return true }
`, "signature mismatch Assert"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			goldenDir, requireDir := t.TempDir(), t.TempDir()
			write(goldenDir, "golden.go", goldenSrc)
			write(requireDir, "require.go", tc.require)
			err := audit.GoldenParity(goldenDir, requireDir)
			switch {
			case tc.want == "" && err != nil:
				t.Errorf("GoldenParity failed on parity:\n%v", err)
			case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)):
				t.Errorf("GoldenParity error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
	if err := audit.GoldenParity(filepath.Join(t.TempDir(), "nope"), "."); err == nil {
		t.Error("GoldenParity passed for a missing golden dir")
	}
}

func TestMethodsAreNotPackageWrappers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	src := "package require\ntype fatalTB struct{}\nfunc (f fatalTB) Errorf(format string, args ...any) {}\nfunc Fee(t TB) {}\nfunc Group(t TB) {}\n"
	if err := os.WriteFile(filepath.Join(dir, "r.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := audit.WrappersIn(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got["Fee"].Name != "Fee" {
		t.Errorf("WrappersIn = %v, want only Fee", got)
	}
}
