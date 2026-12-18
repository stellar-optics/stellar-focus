package cli

// The cache command: inspect, prune and clear focus's local caches.
//
// focus writes three kinds of local state under .focus: the capture cache
// (.focus/cache), the verify cache (.focus/verify-cache.json) and batch
// checkpoints (.focus/batch_<hash>.checkpoint). Before this command the only
// way to manage them was rm -rf .focus, which also lost checkpoints of an
// in-progress batch.

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/spf13/cobra"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

// cacheLocation reports where the three caches live. Capture and checkpoints
// share the .focus directory; the verify cache path honours --verify-cache /
// FOCUS_VERIFY_CACHE through config.verifyCachePath.
type cacheLocation struct {
	captureDir    string
	verifyPath    string
	checkpointDir string
}

func newCacheLocation(cfg *config) cacheLocation {
	captureDir := capture.DefaultCacheDir
	return cacheLocation{
		captureDir:    captureDir,
		verifyPath:    cfg.verifyCachePath(),
		checkpointDir: filepath.Dir(captureDir),
	}
}

// cacheInfo is the machine-readable shape of `focus cache info --format json`.
type cacheInfo struct {
	Capture     capture.CacheStats `json:"capture"`
	Verify      capture.CacheStats `json:"verify"`
	Checkpoints capture.CacheStats `json:"checkpoints"`
}

func newCacheCmd(cfg *config, stdout io.Writer) *cobra.Command {
	var format string

	cmd := &cobra.Command{
		Use:   "cache",
		Short: "Inspect, prune and clear local caches",
		Long: `focus keeps three kinds of local state under .focus:

  capture cache   .focus/cache — fetched transactions and ledger entries,
                  with a TTL and an optional size limit (speed-up only;
                  delete it freely)
  verify cache    .focus/verify-cache.json — the outcome of each fixture's
                  last verify run, used by verify --drifted-only
  checkpoints     .focus/batch_*.checkpoint — resume points for an
                  interrupted batch capture

Subcommands:

  focus cache info                     show entries, bytes and age per cache
  focus cache prune [--max-age] [--max-bytes]
                                       drop expired entries and evict to fit
  focus cache clear [--capture] [--verify] [--checkpoints]
                                       remove caches (all three by default)

All subcommands accept --format json for scripting.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error { return cmd.Help() },
	}

	cmd.PersistentFlags().StringVar(&format, "format", "text", "output format: text or json")
	cmd.AddCommand(
		newCacheInfoCmd(cfg, stdout, &format),
		newCachePruneCmd(cfg, stdout, &format),
		newCacheClearCmd(cfg, stdout, &format),
	)
	return cmd
}

func newCacheInfoCmd(cfg *config, stdout io.Writer, format *string) *cobra.Command {
	return &cobra.Command{
		Use:   "info",
		Short: "Show the size and age of each local cache",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validCacheFormat(*format); err != nil {
				return err
			}
			loc := newCacheLocation(cfg)
			info, err := collectCacheInfo(loc)
			if err != nil {
				return failureErrorf("%v", err)
			}
			return writeCacheInfo(stdout, info, *format)
		},
	}
}

func newCachePruneCmd(cfg *config, stdout io.Writer, format *string) *cobra.Command {
	var maxAge time.Duration
	var maxBytes int64

	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Remove expired entries and evict to fit a size limit",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validCacheFormat(*format); err != nil {
				return err
			}
			if maxBytes < 0 {
				return usageErrorf("--max-bytes must not be negative, got %d", maxBytes)
			}
			loc := newCacheLocation(cfg)
			pruned, err := pruneCaches(loc, maxAge, maxBytes)
			if err != nil {
				return failureErrorf("%v", err)
			}
			if *format == "json" {
				return writeJSON(stdout, pruned)
			}
			fmt.Fprintf(stdout, "capture cache: pruned %d expired/evicted entries\n", pruned.Capture)
			fmt.Fprintf(stdout, "verify cache: removed %d expired entries\n", pruned.Verify)
			fmt.Fprintf(stdout, "checkpoints: removed %d expired files\n", pruned.Checkpoints)
			return nil
		},
	}
	cmd.Flags().DurationVar(&maxAge, "max-age", 0,
		"remove entries older than this age (default: the cache TTL, 24h)")
	cmd.Flags().Int64Var(&maxBytes, "max-bytes", 0,
		"evict least-recently-used capture entries until the cache fits (0 = unbounded)")
	return cmd
}

func newCacheClearCmd(cfg *config, stdout io.Writer, format *string) *cobra.Command {
	var captureFlag, verifyFlag, checkpointsFlag bool

	cmd := &cobra.Command{
		Use:   "clear",
		Short: "Remove local caches",
		Long: `Remove local cache state. With no selector all three caches are cleared:

  --capture      remove .focus/cache (leaves checkpoints and verify cache)
  --verify       remove .focus/verify-cache.json
  --checkpoints  remove .focus/batch_*.checkpoint files`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validCacheFormat(*format); err != nil {
				return err
			}
			if !captureFlag && !verifyFlag && !checkpointsFlag {
				captureFlag, verifyFlag, checkpointsFlag = true, true, true
			}
			loc := newCacheLocation(cfg)
			cleared, err := clearCaches(loc, captureFlag, verifyFlag, checkpointsFlag)
			if err != nil {
				return failureErrorf("%v", err)
			}
			if *format == "json" {
				return writeJSON(stdout, cleared)
			}
			fmt.Fprintf(stdout, "cleared capture=%v verify=%v checkpoints=%v\n",
				cleared.Capture, cleared.Verify, cleared.Checkpoints)
			return nil
		},
	}
	cmd.Flags().BoolVar(&captureFlag, "capture", false, "clear the capture cache")
	cmd.Flags().BoolVar(&verifyFlag, "verify", false, "clear the verify cache")
	cmd.Flags().BoolVar(&checkpointsFlag, "checkpoints", false, "clear batch checkpoints")
	return cmd
}

func validCacheFormat(format string) error {
	switch format {
	case "text", "json":
		return nil
	default:
		return usageErrorf("format must be %q or %q, got %q", "text", "json", format)
	}
}

func writeJSON(w io.Writer, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return failureErrorf("rendering JSON: %v", err)
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}

func collectCacheInfo(loc cacheLocation) (cacheInfo, error) {
	var info cacheInfo
	var err error
	if info.Capture, err = capture.NewCache(loc.captureDir, 0).Stats(); err != nil {
		return info, err
	}
	if info.Verify, err = verifyCacheStats(loc.verifyPath); err != nil {
		return info, err
	}
	if info.Checkpoints, err = checkpointStats(loc.checkpointDir); err != nil {
		return info, err
	}
	return info, nil
}

func verifyCacheStats(path string) (capture.CacheStats, error) {
	var stats capture.CacheStats
	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return stats, nil
		}
		return stats, fmt.Errorf("reading verify cache %s: %w", path, err)
	}
	stats.Bytes = int64(len(data))

	var cache verifyCache
	if json.Unmarshal(data, &cache) == nil && cache.Format == verifyCacheFormat {
		var oldest, newest time.Time
		for _, entry := range cache.Fixtures {
			stats.Entries++
			at, parseErr := time.Parse(time.RFC3339, entry.CheckedAt)
			if parseErr != nil {
				continue
			}
			if oldest.IsZero() || at.Before(oldest) {
				oldest = at
			}
			if newest.IsZero() || at.After(newest) {
				newest = at
			}
		}
		if !oldest.IsZero() {
			stats.Oldest = oldest.UTC().Format(time.RFC3339)
		}
		if !newest.IsZero() {
			stats.Newest = newest.UTC().Format(time.RFC3339)
		}
	}
	return stats, nil
}

func checkpointFiles(dir string) ([]string, error) {
	matches, err := filepath.Glob(filepath.Join(dir, "batch_*.checkpoint"))
	if err != nil {
		return nil, err
	}
	return matches, nil
}

func checkpointStats(dir string) (capture.CacheStats, error) {
	var stats capture.CacheStats
	files, err := checkpointFiles(dir)
	if err != nil {
		return stats, err
	}
	var oldest, newest time.Time
	for _, path := range files {
		info, statErr := os.Stat(path)
		if statErr != nil {
			continue
		}
		stats.Entries++
		stats.Bytes += info.Size()
		at := info.ModTime()
		if oldest.IsZero() || at.Before(oldest) {
			oldest = at
		}
		if newest.IsZero() || at.After(newest) {
			newest = at
		}
	}
	if !oldest.IsZero() {
		stats.Oldest = oldest.UTC().Format(time.RFC3339)
	}
	if !newest.IsZero() {
		stats.Newest = newest.UTC().Format(time.RFC3339)
	}
	return stats, nil
}

func writeCacheInfo(stdout io.Writer, info cacheInfo, format string) error {
	if format == "json" {
		return writeJSON(stdout, info)
	}
	write := func(label string, stats capture.CacheStats) {
		if stats.Entries == 0 {
			fmt.Fprintf(stdout, "%s: empty\n", label)
			return
		}
		fmt.Fprintf(stdout, "%s: %d entries, %d bytes", label, stats.Entries, stats.Bytes)
		if stats.Oldest != "" {
			fmt.Fprintf(stdout, ", oldest %s", stats.Oldest)
		}
		if stats.Newest != "" {
			fmt.Fprintf(stdout, ", newest %s", stats.Newest)
		}
		fmt.Fprintln(stdout)
	}
	write("capture cache", info.Capture)
	write("verify cache", info.Verify)
	write("checkpoints", info.Checkpoints)
	return nil
}

type cachePruneResult struct {
	Capture     int `json:"capture"`
	Verify      int `json:"verify"`
	Checkpoints int `json:"checkpoints"`
}

func pruneCaches(loc cacheLocation, maxAge time.Duration, maxBytes int64) (cachePruneResult, error) {
	var result cachePruneResult

	// Capture cache: Capture.Prune removes expired entries and evicts LRU
	// entries to fit maxBytes. A zero maxAge uses the cache's default TTL.
	before, err := capture.NewCache(loc.captureDir, 0).Stats()
	if err != nil {
		return result, err
	}
	if err := capture.NewCache(loc.captureDir, maxAge).Prune(maxBytes, maxAge); err != nil {
		return result, err
	}
	after, err := capture.NewCache(loc.captureDir, 0).Stats()
	if err != nil {
		return result, err
	}
	result.Capture = before.Entries - after.Entries

	if maxAge <= 0 {
		maxAge = capture.DefaultCacheTTL
	}
	cutoff := time.Now().Add(-maxAge)

	// Verify cache: drop entries checked before the cutoff.
	data, err := os.ReadFile(loc.verifyPath)
	if err == nil {
		var cache verifyCache
		if json.Unmarshal(data, &cache) == nil && cache.Format == verifyCacheFormat {
			kept := map[string]verifyCacheEntry{}
			removed := 0
			for key, entry := range cache.Fixtures {
				at, parseErr := time.Parse(time.RFC3339, entry.CheckedAt)
				if parseErr == nil && at.Before(cutoff) {
					removed++
					continue
				}
				kept[key] = entry
			}
			if removed > 0 {
				cache.Fixtures = kept
				if saveErr := cache.save(loc.verifyPath); saveErr != nil {
					return result, saveErr
				}
				result.Verify = removed
			}
		}
	} else if !os.IsNotExist(err) {
		return result, fmt.Errorf("reading verify cache %s: %w", loc.verifyPath, err)
	}

	// Batch checkpoints: drop files older than the cutoff.
	files, err := checkpointFiles(loc.checkpointDir)
	if err != nil {
		return result, err
	}
	for _, path := range files {
		info, statErr := os.Stat(path)
		if statErr != nil || !info.ModTime().Before(cutoff) {
			continue
		}
		if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
			return result, fmt.Errorf("removing checkpoint %s: %w", path, removeErr)
		}
		result.Checkpoints++
	}
	return result, nil
}

type cacheClearResult struct {
	Capture     bool `json:"capture"`
	Verify      bool `json:"verify"`
	Checkpoints bool `json:"checkpoints"`
}

func clearCaches(loc cacheLocation, captureFlag, verifyFlag, checkpointsFlag bool) (cacheClearResult, error) {
	var result cacheClearResult
	if captureFlag {
		if err := os.RemoveAll(loc.captureDir); err != nil {
			return result, fmt.Errorf("clearing capture cache %s: %w", loc.captureDir, err)
		}
		result.Capture = true
	}
	if verifyFlag {
		if err := os.Remove(loc.verifyPath); err != nil && !os.IsNotExist(err) {
			return result, fmt.Errorf("clearing verify cache %s: %w", loc.verifyPath, err)
		}
		result.Verify = true
	}
	if checkpointsFlag {
		files, err := checkpointFiles(loc.checkpointDir)
		if err != nil {
			return result, err
		}
		for _, path := range files {
			if removeErr := os.Remove(path); removeErr != nil && !os.IsNotExist(removeErr) {
				return result, fmt.Errorf("clearing checkpoint %s: %w", path, removeErr)
			}
		}
		result.Checkpoints = true
	}
	return result, nil
}
