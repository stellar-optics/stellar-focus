package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func writeLegacyFixture(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path,
		[]byte(`{"type":"TransactionEnvelope","xdr":"AAAA"}`), 0o600); err != nil {
		t.Fatalf("writing legacy fixture: %v", err)
	}
}

func TestMigrateUpgradesLegacyFixture(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.golden.json")
	writeLegacyFixture(t, path)

	stdout, stderr, err := run(t, "migrate", dir)
	if err != nil {
		t.Fatalf("migrate: %v\nstderr: %s", err, stderr)
	}
	if !strings.Contains(stdout, "migrated") {
		t.Errorf("expected a migration to be reported, got:\n%s", stdout)
	}

	f, err := golden.Load(path)
	if err != nil {
		t.Fatalf("loading migrated fixture: %v", err)
	}
	if f.Format != golden.FormatVersion {
		t.Errorf("got format %q, want %q", f.Format, golden.FormatVersion)
	}
}

func TestMigrateIsIdempotent(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.golden.json")
	writeLegacyFixture(t, path)

	if _, stderr, err := run(t, "migrate", dir); err != nil {
		t.Fatalf("first migrate: %v\nstderr: %s", err, stderr)
	}
	stdout, stderr, err := run(t, "migrate", dir)
	if err != nil {
		t.Fatalf("second migrate: %v\nstderr: %s", err, stderr)
	}
	if !strings.Contains(stdout, "0 migrated") && !strings.Contains(stdout, "1 already current") {
		t.Errorf("expected the second run to report no further migration, got:\n%s", stdout)
	}
}

func TestMigrateDryRunMakesNoWrites(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "legacy.golden.json")
	writeLegacyFixture(t, path)

	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}

	stdout, stderr, err := run(t, "migrate", "--dry-run", dir)
	if err != nil {
		t.Fatalf("migrate --dry-run: %v\nstderr: %s", err, stderr)
	}
	if !strings.Contains(stdout, "would migrate") {
		t.Errorf("expected --dry-run to report a planned migration, got:\n%s", stdout)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	if string(before) != string(after) {
		t.Error("--dry-run must not write any file")
	}
}

func TestMigrateDefaultsToTestdata(t *testing.T) {
	// No path argument and no testdata directory present: collectFixtures
	// should fail cleanly rather than panicking.
	dir := t.TempDir()
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatalf("Getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("Chdir: %v", err)
	}
	t.Cleanup(func() { _ = os.Chdir(cwd) })

	if _, _, err := run(t, "migrate"); err == nil {
		t.Fatal("expected an error when testdata does not exist")
	}
}
