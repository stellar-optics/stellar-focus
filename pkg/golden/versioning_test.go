package golden_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestCheckFormatVersion(t *testing.T) {
	if err := golden.CheckFormatVersion(golden.FormatVersion); err != nil {
		t.Fatalf("current version rejected: %v", err)
	}
	if err := golden.CheckFormatVersion(""); err != nil {
		t.Fatalf("legacy (N-1) version rejected: %v", err)
	}
	if err := golden.CheckFormatVersion("focus/v99-from-the-future"); err == nil {
		t.Fatal("expected an unsupported version to be rejected")
	}
}

func TestFormatVersionWarning(t *testing.T) {
	if w := golden.FormatVersionWarning(golden.FormatVersion); w != "" {
		t.Fatalf("expected no warning for the current version, got %q", w)
	}
	if w := golden.FormatVersionWarning(""); w == "" {
		t.Fatal("expected a warning for the legacy (N-1) version")
	}
	if w := golden.FormatVersionWarning("focus/v99-from-the-future"); w != "" {
		t.Fatalf("expected no warning for an unsupported version (it is an error, not a warning), got %q", w)
	}
}

func TestMigrateFixtureIdempotent(t *testing.T) {
	f := &golden.Fixture{Format: "", Type: "TransactionEnvelope", XDR: "AAAA"}

	changed, err := golden.MigrateFixture(f)
	if err != nil {
		t.Fatalf("migrating a legacy fixture: %v", err)
	}
	if !changed {
		t.Fatal("expected the legacy fixture to be reported as changed")
	}
	if f.Format != golden.FormatVersion {
		t.Fatalf("got format %q, want %q", f.Format, golden.FormatVersion)
	}

	// Running it again on an already-current fixture must be a safe no-op.
	changed, err = golden.MigrateFixture(f)
	if err != nil {
		t.Fatalf("migrating an already-current fixture: %v", err)
	}
	if changed {
		t.Fatal("expected migrating an already-current fixture to report no change")
	}
}

func TestMigrateFixtureUnmigratable(t *testing.T) {
	f := &golden.Fixture{Format: "focus/v99-from-the-future", Type: "TransactionEnvelope", XDR: "AAAA"}
	if _, err := golden.MigrateFixture(f); err == nil {
		t.Fatal("expected migrating a fixture from an unknown version to fail")
	}
}

func TestLoadAcceptsLegacyFormatWithWarning(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.golden.json")
	// No "format" key at all — what a fixture written before the field
	// existed looks like on disk.
	if err := os.WriteFile(path, []byte(`{"type":"TransactionEnvelope","xdr":"AAAA"}`), 0o600); err != nil {
		t.Fatalf("writing legacy fixture: %v", err)
	}

	f, err := golden.Load(path)
	if err != nil {
		t.Fatalf("Load rejected a legacy (N-1) fixture: %v", err)
	}
	if f.Format != "" {
		t.Fatalf("Load must not silently rewrite the fixture's format field; got %q", f.Format)
	}
}

func TestLoadRejectsTooOldFormat(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "too-old.golden.json")
	if err := os.WriteFile(path, []byte(`{"format":"focus/v99-from-the-future","type":"TransactionEnvelope","xdr":"AAAA"}`), 0o600); err != nil {
		t.Fatalf("writing fixture: %v", err)
	}

	if _, err := golden.Load(path); err == nil {
		t.Fatal("expected Load to reject an unsupported format version")
	}
}
