package capture_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

type countingRemoteProvider struct {
	data        []byte
	etag        string
	calls       int
	ifNoneMatch string
	notModified bool
}

func (p *countingRemoteProvider) Scheme() string { return "s3" }

func (p *countingRemoteProvider) ReadObject(ctx context.Context, uri string) ([]byte, error) {
	p.calls++
	return p.data, nil
}

func (p *countingRemoteProvider) ReadObjectConditional(ctx context.Context, uri, etag string) ([]byte, string, bool, error) {
	p.calls++
	p.ifNoneMatch = etag
	if etag != "" && p.notModified {
		return nil, etag, true, nil
	}
	return p.data, p.etag, false, nil
}

func TestFetchRemoteWithCacheDetectsTruncatedEntry(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	provider := &countingRemoteProvider{data: []byte("hello remote object"), etag: `"v1"`}
	uri := "s3://bucket/dumps/a.xdr"

	got, err := capture.FetchRemoteWithCache(context.Background(), provider, uri, dir)
	if err != nil || string(got) != "hello remote object" {
		t.Fatalf("first fetch = %q, %v", got, err)
	}
	if provider.calls != 1 {
		t.Fatalf("calls = %d, want 1", provider.calls)
	}

	// Truncate the cached data file; the next read must notice and refetch.
	entries, err := os.ReadDir(filepath.Join(dir, "remote"))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	truncated := false
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".xdr") {
			if err := os.WriteFile(filepath.Join(dir, "remote", entry.Name()), []byte("hel"), 0o644); err != nil {
				t.Fatalf("truncating cache: %v", err)
			}
			truncated = true
		}
	}
	if !truncated {
		t.Fatal("no cached .xdr file was written")
	}

	got, err = capture.FetchRemoteWithCache(context.Background(), provider, uri, dir)
	if err != nil || string(got) != "hello remote object" {
		t.Fatalf("second fetch = %q, %v", got, err)
	}
	if provider.calls != 2 {
		t.Errorf("calls = %d, want 2 (truncated entry must be refetched)", provider.calls)
	}
}

func TestFetchRemoteWithCacheHonoursTTLAndETag(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	provider := &countingRemoteProvider{data: []byte("payload"), etag: `"v1"`, notModified: true}
	uri := "s3://bucket/dumps/b.xdr"

	if _, err := capture.FetchRemoteWithCacheWithOptions(context.Background(), provider, uri,
		capture.RemoteCacheOptions{Dir: dir, TTL: time.Hour}); err != nil {
		t.Fatalf("first fetch: %v", err)
	}

	// Age the metadata so the entry is stale.
	entries, err := os.ReadDir(filepath.Join(dir, "remote"))
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".meta.json") {
			continue
		}
		path := filepath.Join(dir, "remote", entry.Name())
		raw, err := os.ReadFile(path)
		var meta map[string]any
		if err != nil || json.Unmarshal(raw, &meta) != nil {
			t.Fatalf("reading metadata: %v", err)
		}
		meta["storedAt"] = time.Now().Add(-2 * time.Hour).UTC().Format(time.RFC3339)
		updated, _ := json.Marshal(meta)
		if err := os.WriteFile(path, updated, 0o644); err != nil {
			t.Fatalf("aging metadata: %v", err)
		}
	}

	got, err := capture.FetchRemoteWithCacheWithOptions(context.Background(), provider, uri,
		capture.RemoteCacheOptions{Dir: dir, TTL: time.Hour})
	if err != nil || string(got) != "payload" {
		t.Fatalf("revalidated fetch = %q, %v", got, err)
	}
	if provider.calls != 2 {
		t.Errorf("calls = %d, want 2 after TTL expiry", provider.calls)
	}
	if provider.ifNoneMatch != `"v1"` {
		t.Errorf("If-None-Match = %q, want the cached ETag", provider.ifNoneMatch)
	}
}

func TestFetchRemoteWithCacheNoCacheSkipsCacheAndWarningsSurfaceWriteErrors(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	provider := &countingRemoteProvider{data: []byte("data")}
	uri := "s3://bucket/dumps/c.xdr"
	if _, err := capture.FetchRemoteWithCacheWithOptions(context.Background(), provider, uri,
		capture.RemoteCacheOptions{Dir: dir, NoCache: true}); err != nil {
		t.Fatalf("no-cache fetch: %v", err)
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) != 0 {
		t.Errorf("no-cache wrote %d cache entries", len(entries))
	}

	// A file where the cache directory should be makes the cache write fail;
	// the fetch must still succeed and report a warning.
	blocker := filepath.Join(t.TempDir(), "cache-file")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatalf("blocker: %v", err)
	}
	var warning string
	got, err := capture.FetchRemoteWithCacheWithOptions(context.Background(), provider, uri,
		capture.RemoteCacheOptions{
			Dir: blocker,
			Warnf: func(format string, args ...any) {
				warning = fmt.Sprintf(format, args...)
			},
		})
	if err != nil || string(got) != "data" {
		t.Fatalf("fetch with broken cache = %q, %v", got, err)
	}
	if warning == "" {
		t.Error("cache write failure did not surface as a warning")
	}
}
