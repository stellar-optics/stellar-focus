package capture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/stellar-optics/stellar-focus/internal/atomicwrite"
)

// DefaultCacheDir is where a Scraper keeps fetched records, relative to the
// working directory. It sits under .focus so a single directory name covers
// every local artifact the tool writes, and it is meant to be gitignored:
// the cache is a speed-up, never a source of truth.
const DefaultCacheDir = ".focus/cache"

// CacheFormat identifies the cache entry layout, so a future change is
// detected rather than silently misread.
const CacheFormat = "focus/cache/v1"

// DefaultCacheTTL is how long a cached fetch stays fresh when no TTL is
// given. A day is long enough that a re-run of the same captures is served
// from disk, and short enough that a re-capture picks up chain movement
// without anyone having to think about it.
const DefaultCacheTTL = 24 * time.Hour

// CacheEntry is the on-disk form of one cached fetch.
type CacheEntry struct {
	// Format identifies the layout version.
	Format string `json:"format"`
	// Endpoint and Key record what was fetched, so an entry found by hash
	// can still be inspected and sanity-checked by a human.
	Endpoint string `json:"endpoint"`
	Key      string `json:"key"`
	StoredAt string `json:"storedAt"`
	// LastAccessedAt is set when the entry is written. It is not refreshed
	// on a cache hit: Get bumps the file's mtime instead, which is what
	// Prune now reads to evict the least-recently-used entries when the
	// cache outgrows its byte limit. The field stays so an entry written by
	// an older version of this package is still a well-formed CacheEntry.
	LastAccessedAt string   `json:"lastAccessedAt,omitempty"`
	Records        []Record `json:"records"`
}

// Cache stores fetched records on disk, keyed by CacheKey.
//
// The zero TTL means entries never expire; any positive TTL ages them out.
// A Cache is safe for concurrent use.
type Cache struct {
	dir string
	ttl time.Duration
	now func() time.Time

	mu sync.Mutex
}

// NewCache returns a cache rooted at dir. A dir of "" disables storage:
// Get always misses and Put is a no-op, so callers can pass a nil cache or
// an empty-dir cache without branching.
func NewCache(dir string, ttl time.Duration) *Cache {
	if ttl <= 0 {
		ttl = DefaultCacheTTL
	}
	return &Cache{dir: dir, ttl: ttl, now: time.Now}
}

// Dir reports the cache root.
func (c *Cache) Dir() string { return c.dir }

// CacheKey derives a stable cache key from the parts of a request — the
// endpoint, the method, the hash or ledger key. NUL joins the parts so no
// combination of part boundaries can collide: ("ab","c") and ("a","bc")
// hash differently.
func CacheKey(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// Get returns the cached records for key, if present and fresh.
//
// A malformed or unreadable entry is a miss, not an error: the cache exists
// to save network calls, and refusing to fall back to the network because a
// cache file is damaged would make the cache a new way to fail.
func (c *Cache) Get(key string) ([]Record, bool) {
	if c == nil || c.dir == "" {
		return nil, false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	data, err := os.ReadFile(c.path(key))
	if err != nil {
		return nil, false
	}

	var entry CacheEntry
	if json.Unmarshal(data, &entry) != nil || entry.Format != CacheFormat {
		return nil, false
	}

	now := c.now()
	storedAt, err := time.Parse(time.RFC3339, entry.StoredAt)
	if err != nil {
		return nil, false
	}
	if c.ttl > 0 && now.Sub(storedAt) > c.ttl {
		return nil, false
	}

	// Record the hit so Prune can evict by least-recent use. Only the file's
	// mtime is touched, not its content: rewriting the whole entry with
	// MarshalIndent on every hit paid a disk write per read and raced with
	// a concurrent Get or Put touching the same key, risking a corrupted or
	// truncated entry. Chtimes is a single metadata syscall with no read of
	// the file's content and nothing to corrupt. A failure to bump it must
	// not turn a valid cache hit into a miss; the cache is a speed-up, not
	// a source of truth.
	if err := os.Chtimes(c.path(key), now, now); err != nil {
		// Best effort, for the reason above.
		return entry.Records, true
	}

	return entry.Records, true
}

// Put stores records under key, replacing any previous entry.
func (c *Cache) Put(key string, records []Record) error {
	if c == nil || c.dir == "" {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now().UTC()
	entry := CacheEntry{
		Format:         CacheFormat,
		Key:            key,
		StoredAt:       now.Format(time.RFC3339),
		LastAccessedAt: now.Format(time.RFC3339),
		Records:        records,
	}
	return c.writeEntry(key, entry)
}

// writeEntry replaces the file backing key, atomically.
func (c *Cache) writeEntry(key string, entry CacheEntry) error {
	data, err := json.MarshalIndent(entry, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding cache entry %s: %w", key, err)
	}
	if err := atomicwrite.WriteFile(c.path(key), append(data, '\n'), 0o644); err != nil {
		return fmt.Errorf("storing cache entry %s: %w", key, err)
	}
	return nil
}

// CacheObjectFormat identifies the metadata layout of a cached remote object.
const CacheObjectFormat = "focus/cache-object/v1"

// CacheObject is the metadata stored beside a cached remote object. The data
// itself lives next to it, and SHA256 and Size are checked on every read so a
// truncated or damaged file is a miss rather than a corrupt hit.
type CacheObject struct {
	Format         string `json:"format"`
	URI            string `json:"uri,omitempty"`
	StoredAt       string `json:"storedAt"`
	LastAccessedAt string `json:"lastAccessedAt,omitempty"`
	SHA256         string `json:"sha256"`
	Size           int    `json:"size"`
	ETag           string `json:"etag,omitempty"`
}

// GetObject returns a cached remote object and its metadata if the entry is
// present, fresh, and its content matches the recorded hash and size.
func (c *Cache) GetObject(key string) (CacheObject, []byte, bool) {
	return c.loadObject(key, true)
}

// GetObjectIgnoringTTL is GetObject without the age check, so a stale entry
// can still supply its ETag and content for a conditional revalidation.
func (c *Cache) GetObjectIgnoringTTL(key string) (CacheObject, []byte, bool) {
	return c.loadObject(key, false)
}

// PeekObjectMeta returns a cached object's metadata without checking age or
// reading its data.
func (c *Cache) PeekObjectMeta(key string) (CacheObject, bool) {
	if c == nil || c.dir == "" {
		return CacheObject{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	meta, ok := c.readObjectMeta(key)
	return meta, ok
}

func (c *Cache) loadObject(key string, checkTTL bool) (CacheObject, []byte, bool) {
	if c == nil || c.dir == "" {
		return CacheObject{}, nil, false
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	meta, ok := c.readObjectMeta(key)
	if !ok {
		return CacheObject{}, nil, false
	}
	storedAt, err := time.Parse(time.RFC3339, meta.StoredAt)
	if err != nil {
		return CacheObject{}, nil, false
	}
	now := c.now()
	if checkTTL && c.ttl > 0 && now.Sub(storedAt) > c.ttl {
		return CacheObject{}, nil, false
	}

	data, err := os.ReadFile(c.objectDataPath(key))
	if err != nil {
		return CacheObject{}, nil, false
	}
	if len(data) != meta.Size || hashData(data) != meta.SHA256 {
		return CacheObject{}, nil, false
	}

	meta.LastAccessedAt = now.UTC().Format(time.RFC3339)
	if err := c.writeObjectMeta(key, meta); err != nil {
		// A failed timestamp update must not turn a valid hit into a miss.
		return meta, data, true
	}
	return meta, data, true
}

func (c *Cache) readObjectMeta(key string) (CacheObject, bool) {
	rawMeta, err := os.ReadFile(c.objectMetaPath(key))
	if err != nil {
		return CacheObject{}, false
	}
	var meta CacheObject
	if json.Unmarshal(rawMeta, &meta) != nil || meta.Format != CacheObjectFormat {
		return CacheObject{}, false
	}
	return meta, true
}

// PutObject stores a remote object and its metadata, replacing any previous
// entry. The data is written first and the metadata second, both atomically,
// so an interrupted write leaves an entry that fails verification.
func (c *Cache) PutObject(key string, meta CacheObject, data []byte) error {
	if c == nil || c.dir == "" {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.now().UTC().Format(time.RFC3339)
	meta.Format = CacheObjectFormat
	meta.StoredAt = now
	meta.LastAccessedAt = now
	meta.Size = len(data)
	meta.SHA256 = hashData(data)

	if err := atomicwrite.WriteFile(c.objectDataPath(key), data, 0o644); err != nil {
		return fmt.Errorf("storing cached object %s: %w", key, err)
	}
	if err := c.writeObjectMeta(key, meta); err != nil {
		return fmt.Errorf("storing object metadata %s: %w", key, err)
	}
	return nil
}

func (c *Cache) writeObjectMeta(key string, meta CacheObject) error {
	data, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding object metadata %s: %w", key, err)
	}
	return atomicwrite.WriteFile(c.objectMetaPath(key), append(data, '\n'), 0o644)
}

func (c *Cache) objectDataPath(key string) string {
	return filepath.Join(c.dir, key+".xdr")
}

func (c *Cache) objectMetaPath(key string) string {
	return filepath.Join(c.dir, key+".meta.json")
}

func hashData(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// Prune expires stale entries and evicts the least-recently-used ones until
// the cache fits within maxBytes.
//
// A ttl of zero or less uses the cache's configured TTL. A maxBytes of zero
// or less leaves the size unbounded, so a caller can prune by age alone. An
// entry's last access is refreshed by Get, so repeated fetches keep a hot
// entry alive while a cold one ages out first. Missing files are ignored: a
// concurrent Get or another process may have removed them already.
func (c *Cache) Prune(maxBytes int64, ttl time.Duration) error {
	if c == nil || c.dir == "" {
		return nil
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	dirEntries, err := os.ReadDir(c.dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading cache dir %s: %w", c.dir, err)
	}

	if ttl <= 0 {
		ttl = c.ttl
	}
	now := c.now()

	files := make([]cacheFile, 0, len(dirEntries))
	var total int64
	for _, entry := range dirEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			// Temporary files from an interrupted Put are not entries.
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		file := cacheFile{
			path:     filepath.Join(c.dir, entry.Name()),
			size:     info.Size(),
			accessed: info.ModTime(),
		}
		// file.accessed already holds the file's mtime, which Get bumps on
		// every hit via Chtimes: that is the access clock now, not the
		// entry's LastAccessedAt field, which Get no longer rewrites and so
		// would read back as the time of the last Put, not the last Get.
		if data, err := os.ReadFile(file.path); err == nil {
			var stored CacheEntry
			if json.Unmarshal(data, &stored) == nil && stored.Format == CacheFormat {
				if at, err := time.Parse(time.RFC3339, stored.StoredAt); err == nil {
					file.storedAt = at
				}
			}
		}

		if ttl > 0 && !file.storedAt.IsZero() && now.Sub(file.storedAt) > ttl {
			if err := os.Remove(file.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				return fmt.Errorf("pruning expired cache entry %s: %w", file.path, err)
			}
			continue
		}

		files = append(files, file)
		total += file.size
	}

	if maxBytes <= 0 || total <= maxBytes {
		return nil
	}

	// Oldest access first. A stable sort keeps the outcome deterministic when
	// two entries share a timestamp.
	sort.SliceStable(files, func(i, j int) bool {
		return files[i].accessed.Before(files[j].accessed)
	})
	for _, file := range files {
		if total <= maxBytes {
			break
		}
		if err := os.Remove(file.path); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return fmt.Errorf("evicting cache entry %s: %w", file.path, err)
		}
		total -= file.size
	}
	return nil
}

// cacheFile is one cache entry as Prune sees it.
type cacheFile struct {
	path     string
	size     int64
	storedAt time.Time
	accessed time.Time
}

// path is the file backing one key.
func (c *Cache) path(key string) string {
	return filepath.Join(c.dir, key+".json")
}

// Limiter spaces out calls to a live endpoint so a capture run does not
// arrive as a burst. It waits rather than failing: a slow run is better than
// a rate-limited one.
//
// Limiter is safe for concurrent use.
type Limiter struct {
	// Interval is the minimum time between two acquisitions.
	Interval time.Duration

	now   func() time.Time
	sleep func(ctx context.Context, d time.Duration) error

	mu   sync.Mutex
	last time.Time
}

// NewLimiter returns a limiter with the given minimum interval. A non-
// positive interval disables limiting: Wait returns immediately.
func NewLimiter(interval time.Duration) *Limiter {
	return &Limiter{
		Interval: interval,
		now:      time.Now,
		sleep: func(ctx context.Context, d time.Duration) error {
			timer := time.NewTimer(d)
			defer timer.Stop()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-timer.C:
				return nil
			}
		},
	}
}

// Wait blocks until the caller may make the next call, or until ctx is
// done.
func (l *Limiter) Wait(ctx context.Context) error {
	if l == nil || l.Interval <= 0 {
		return nil
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	if !l.last.IsZero() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if wait := l.Interval - l.now().Sub(l.last); wait > 0 {
			if err := l.sleep(ctx, wait); err != nil {
				return err
			}
		}
	}
	l.last = l.now()
	return nil
}

// Scraper is a Source that wraps another Source with rate limiting and a
// local cache — the "live chain scraper" the capture commands use so a
// repetitive run is fast for the caller and gentle on the endpoint.
//
// Every fetch is rate limited; a fresh cache entry skips the network
// entirely. Errors from the underlying source pass through unchanged, so
// ErrNotFound stays distinguishable with errors.Is.
//
// Scraper is safe for concurrent use, as long as the wrapped Source is.
type Scraper struct {
	src     Source
	cache   *Cache
	limiter *Limiter
}

// NewScraper wraps src. A nil cache disables caching; a nil or
// zero-interval limiter disables rate limiting, so NewScraper(src, nil, 0)
// is a plain pass-through with the same behaviour as src itself.
func NewScraper(src Source, cache *Cache, limiter *Limiter) *Scraper {
	return &Scraper{src: src, cache: cache, limiter: limiter}
}

// Name implements Source.
func (s *Scraper) Name() string { return s.src.Name() }

// Network implements Source.
func (s *Scraper) Network() string { return s.src.Network() }

// Endpoint implements Source.
func (s *Scraper) Endpoint() string { return s.src.Endpoint() }

// Transaction implements Source, serving from the cache when the entry is
// fresh and hitting the network otherwise.
func (s *Scraper) Transaction(ctx context.Context, hash string) ([]Record, error) {
	key := CacheKey(s.src.Endpoint(), "transaction", hash)
	if records, ok := s.cache.Get(key); ok {
		return records, nil
	}

	if err := s.limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("waiting for rate limit: %w", err)
	}

	records, err := s.src.Transaction(ctx, hash)
	if err != nil {
		return nil, err
	}

	if err := s.cache.Put(key, records); err != nil {
		return nil, fmt.Errorf("transaction %s: %w", hash, err)
	}
	return records, nil
}

// LedgerEntries implements LedgerEntriesSource. Cached keys are served
// before batching, misses go to the wrapped source in one batched request when
// it supports batching, and results are cached per key.
func (s *Scraper) LedgerEntries(ctx context.Context, keys []string) (map[string][]Record, error) {
	out := make(map[string][]Record, len(keys))
	var misses []string
	for _, key := range keys {
		cacheKey := CacheKey(s.src.Endpoint(), "ledger-entry", key)
		if records, ok := s.cache.Get(cacheKey); ok {
			out[key] = records
			continue
		}
		misses = append(misses, key)
	}
	if len(misses) == 0 {
		return out, nil
	}

	fetched := make(map[string][]Record, len(misses))
	if batched, ok := s.src.(LedgerEntriesSource); ok {
		if err := s.limiter.Wait(ctx); err != nil {
			return nil, fmt.Errorf("waiting for rate limit: %w", err)
		}
		var err error
		fetched, err = batched.LedgerEntries(ctx, misses)
		if err != nil {
			return nil, err
		}
	} else {
		for _, key := range misses {
			if err := s.limiter.Wait(ctx); err != nil {
				return nil, fmt.Errorf("waiting for rate limit: %w", err)
			}
			records, err := s.src.LedgerEntry(ctx, key)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					fetched[key] = nil
					continue
				}
				return nil, err
			}
			fetched[key] = records
		}
	}

	for _, key := range misses {
		records := fetched[key]
		out[key] = records
		if records == nil {
			continue
		}
		cacheKey := CacheKey(s.src.Endpoint(), "ledger-entry", key)
		if err := s.cache.Put(cacheKey, records); err != nil {
			return nil, fmt.Errorf("ledger entry %s: %w", key, err)
		}
	}
	return out, nil
}

// LedgerEntry implements Source, with the same cache and rate-limit
// behaviour as Transaction.
func (s *Scraper) LedgerEntry(ctx context.Context, key string) ([]Record, error) {
	cacheKey := CacheKey(s.src.Endpoint(), "ledger-entry", key)
	if records, ok := s.cache.Get(cacheKey); ok {
		return records, nil
	}

	if err := s.limiter.Wait(ctx); err != nil {
		return nil, fmt.Errorf("waiting for rate limit: %w", err)
	}

	records, err := s.src.LedgerEntry(ctx, key)
	if err != nil {
		return nil, err
	}

	if err := s.cache.Put(cacheKey, records); err != nil {
		return nil, fmt.Errorf("ledger entry %s: %w", key, err)
	}
	return records, nil
}

// CacheStats summarizes the entries in a cache, for `focus cache info`.
type CacheStats struct {
	// Entries is the number of cache entry files.
	Entries int `json:"entries"`
	// Bytes is their total size on disk.
	Bytes int64 `json:"bytes"`
	// Oldest and Newest are the oldest and newest store times, RFC3339 UTC.
	Oldest string `json:"oldest,omitempty"`
	Newest string `json:"newest,omitempty"`
}

// Stats scans the cache directory and reports its size and age range.
//
// Only top-level entry files are counted, matching Prune: temporary files and
// the separate remote-object directory are not cache entries.
func (c *Cache) Stats() (CacheStats, error) {
	var stats CacheStats
	if c == nil || c.dir == "" {
		return stats, nil
	}

	dirEntries, err := os.ReadDir(c.dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return stats, nil
		}
		return stats, fmt.Errorf("reading cache dir %s: %w", c.dir, err)
	}

	var oldest, newest time.Time
	for _, entry := range dirEntries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		path := filepath.Join(c.dir, entry.Name())
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			continue
		}
		var stored CacheEntry
		if json.Unmarshal(data, &stored) != nil || stored.Format != CacheFormat {
			continue
		}
		stats.Entries++
		stats.Bytes += info.Size()
		at, parseErr := time.Parse(time.RFC3339, stored.StoredAt)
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
	return stats, nil
}
