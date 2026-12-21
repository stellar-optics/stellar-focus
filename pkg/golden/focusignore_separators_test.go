package golden_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// TestFocusignoreRulesMayUseBackslashes checks that a rule written with
// Windows separators excludes the same fixture on every platform.
func TestFocusignoreRulesMayUseBackslashes(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	records := filepath.Join(dir, "records")
	if err := os.MkdirAll(records, 0o755); err != nil {
		t.Fatalf("creating the records directory: %v", err)
	}
	fixture := filepath.Join(records, "draft.golden.json")
	if err := os.WriteFile(fixture, []byte("{}"), 0o600); err != nil {
		t.Fatalf("writing the fixture: %v", err)
	}

	if err := os.WriteFile(filepath.Join(dir, ".focusignore"),
		[]byte(`records\draft.golden.json`), 0o600); err != nil {
		t.Fatalf("writing .focusignore: %v", err)
	}

	ignores, err := golden.LoadIgnore(dir)
	if err != nil {
		t.Fatalf("LoadIgnore: %v", err)
	}
	if !ignores.Matches(fixture) {
		t.Errorf("a backslash rule did not exclude %s", fixture)
	}
}
