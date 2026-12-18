package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

func TestCacheInfoPruneAndClear(t *testing.T) {
	clearFocusEnv(t)
	t.Setenv("FOCUS_VERIFY_CACHE", "")
	dir := t.TempDir()
	t.Chdir(dir)

	// One capture cache entry.
	cache := capture.NewCache(capture.DefaultCacheDir, time.Hour)
	if err := cache.Put("entry", []capture.Record{{Name: "envelope", Type: "TransactionEnvelope", XDR: "AAAA"}}); err != nil {
		t.Fatalf("cache.Put() error = %v", err)
	}
	// One verify cache entry, old enough to prune by age.
	vc := &verifyCache{
		Format: verifyCacheFormat,
		Fixtures: map[string]verifyCacheEntry{
			"old": {
				Outcome:   outcomeOK,
				CheckedAt: time.Now().Add(-48 * time.Hour).UTC().Format(time.RFC3339),
			},
		},
	}
	if err := vc.save(defaultVerifyCachePath); err != nil {
		t.Fatalf("saving verify cache: %v", err)
	}
	// One batch checkpoint, old enough to prune by age.
	checkpoint := filepath.Join(".focus", "batch_abc.checkpoint")
	if err := os.MkdirAll(".focus", 0o755); err != nil {
		t.Fatalf("creating .focus: %v", err)
	}
	if err := os.WriteFile(checkpoint, []byte("{}"), 0o600); err != nil {
		t.Fatalf("writing checkpoint: %v", err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(checkpoint, old, old); err != nil {
		t.Fatalf("Chtimes: %v", err)
	}

	// info (text and JSON).
	stdout, _, err := run(t, "cache", "info")
	if err != nil {
		t.Fatalf("cache info error = %v", err)
	}
	for _, want := range []string{"capture cache: 1 entries", "verify cache: 1 entries", "checkpoints: 1 entries"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("cache info missing %q:\n%s", want, stdout)
		}
	}
	jsonOut, _, err := run(t, "cache", "info", "--format", "json")
	if err != nil {
		t.Fatalf("cache info --format json error = %v", err)
	}
	var parsed cacheInfo
	if err := json.Unmarshal([]byte(jsonOut), &parsed); err != nil {
		t.Fatalf("cache info json invalid: %v\n%s", err, jsonOut)
	}
	if parsed.Capture.Entries != 1 || parsed.Verify.Entries != 1 || parsed.Checkpoints.Entries != 1 {
		t.Errorf("cache info json = %+v", parsed)
	}

	// clear --capture leaves checkpoints and verify cache intact.
	if _, _, err := run(t, "cache", "clear", "--capture"); err != nil {
		t.Fatalf("cache clear --capture error = %v", err)
	}
	if _, err := os.Stat(capture.DefaultCacheDir); !os.IsNotExist(err) {
		t.Error("clear --capture did not remove the capture cache")
	}
	if _, err := os.Stat(checkpoint); err != nil {
		t.Errorf("clear --capture removed a checkpoint: %v", err)
	}
	if _, err := os.Stat(defaultVerifyCachePath); err != nil {
		t.Errorf("clear --capture removed the verify cache: %v", err)
	}

	// Recreate the capture cache, then prune everything by age/size.
	if err := capture.NewCache(capture.DefaultCacheDir, time.Hour).Put("entry", []capture.Record{{Name: "e", XDR: "AAAA"}}); err != nil {
		t.Fatalf("cache.Put() error = %v", err)
	}
	if _, _, err := run(t, "cache", "prune", "--max-age", "1h", "--max-bytes", "1"); err != nil {
		t.Fatalf("cache prune error = %v", err)
	}
	if stats, _ := capture.NewCache(capture.DefaultCacheDir, time.Hour).Stats(); stats.Entries != 0 {
		t.Errorf("prune left %d capture entries", stats.Entries)
	}
	if _, err := os.Stat(checkpoint); !os.IsNotExist(err) {
		t.Error("prune left the old checkpoint")
	}
	info, err := verifyCacheStats(defaultVerifyCachePath)
	if err != nil {
		t.Fatalf("verifyCacheStats() error = %v", err)
	}
	if info.Entries != 0 {
		t.Errorf("prune left %d verify entries", info.Entries)
	}

	// clear with no selector clears all three.
	if err := os.WriteFile(checkpoint, []byte("{}"), 0o600); err != nil {
		t.Fatalf("writing checkpoint: %v", err)
	}
	if _, _, err := run(t, "cache", "clear"); err != nil {
		t.Fatalf("cache clear error = %v", err)
	}
	for _, path := range []string{checkpoint, defaultVerifyCachePath} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("clear left %s", path)
		}
	}
}
