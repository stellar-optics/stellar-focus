package focus_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

// The standard test handles must satisfy focus.TB directly: that is what
// lets every assertion take a *testing.T (or benchmark, or fuzz target)
// with no adapter, including for Cleanup and TempDir.
var (
	_ focus.TB = (*testing.T)(nil)
	_ focus.TB = (*testing.B)(nil)
	_ focus.TB = (*testing.F)(nil)
	_ focus.TB = (*focustest.TB)(nil)
)

// scratchDir is the shape of helper issue #147 is about: it needs a
// temporary directory and teardown, and takes only focus.TB.
func scratchDir(tb focus.TB) string {
	tb.Helper()
	dir := tb.TempDir()
	tb.Cleanup(func() {})
	return dir
}

func TestTBTempDirAndCleanupWithRealTest(t *testing.T) {
	t.Parallel()

	dir := scratchDir(t)
	if dir == "" {
		t.Fatal("TempDir returned an empty path")
	}
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		t.Fatalf("TempDir %q is not a directory: %v", dir, err)
	}
	// The testing package removes it when the test ends; writing into it
	// proves it is usable scratch space, not just a name.
	if err := os.WriteFile(filepath.Join(dir, "fixture.txt"), []byte("x"), 0o600); err != nil {
		t.Fatalf("writing into TempDir: %v", err)
	}
}

func TestTBTempDirAndCleanupWithFake(t *testing.T) {
	t.Parallel()

	tb := focustest.New()
	dir := scratchDir(tb)
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("fake TempDir %q does not exist: %v", dir, err)
	}
	tb.RunCleanups()
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("fake TempDir %q still exists after RunCleanups (err=%v)", dir, err)
	}
	if tb.Failed() {
		t.Errorf("fake recorded failures: %s", tb.Output())
	}
}

// TestCheckRunsCleanupsAndRemovesTempDir pins the adapter's lifecycle: a
// cleanup or temp dir registered inside focus.Check belongs to that call,
// so both are finished by the time Check returns.
func TestCheckRunsCleanupsAndRemovesTempDir(t *testing.T) {
	t.Parallel()

	var dir string
	cleaned := false
	err := focus.Check(func(tb focus.TB) bool {
		dir = tb.TempDir()
		tb.Cleanup(func() { cleaned = true })
		return true
	})
	if err != nil {
		t.Fatalf("Check returned error: %v", err)
	}
	if !cleaned {
		t.Error("cleanup registered inside Check did not run")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("TempDir %q still exists after Check returned (err=%v)", dir, err)
	}
}
