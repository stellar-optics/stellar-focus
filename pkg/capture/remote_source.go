package capture

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RemoteStorageProvider is the abstraction for fetching XDR dumps from remote cloud storage.
type RemoteStorageProvider interface {
	// Scheme returns the URI scheme this provider handles ("s3" or "gs").
	Scheme() string
	// ReadObject downloads or retrieves the object at the given URI.
	ReadObject(ctx context.Context, uri string) ([]byte, error)
}

// ConditionalRemoteStorageProvider is implemented by providers that can
// revalidate a cached object with an ETag. notModified is true when the
// server answered 304 and data is nil.
type ConditionalRemoteStorageProvider interface {
	ReadObjectConditional(ctx context.Context, uri, etag string) (data []byte, newETag string, notModified bool, err error)
}

// ParseRemoteURI parses a cloud object storage URI into scheme, bucket, and key.
// E.g. "s3://my-bucket/path/to/dump.xdr" -> ("s3", "my-bucket", "path/to/dump.xdr").
func ParseRemoteURI(uri string) (scheme, bucket, key string, err error) {
	switch {
	case strings.HasPrefix(uri, "s3://"):
		trimmed := strings.TrimPrefix(uri, "s3://")
		parts := strings.SplitN(trimmed, "/", 2)
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return "", "", "", fmt.Errorf("invalid S3 URI %q: expected s3://<bucket>/<key>", uri)
		}
		return "s3", parts[0], parts[1], nil
	case strings.HasPrefix(uri, "gs://"):
		trimmed := strings.TrimPrefix(uri, "gs://")
		parts := strings.SplitN(trimmed, "/", 2)
		if len(parts) < 2 || parts[0] == "" || parts[1] == "" {
			return "", "", "", fmt.Errorf("invalid GCS URI %q: expected gs://<bucket>/<key>", uri)
		}
		return "gs", parts[0], parts[1], nil
	default:
		return "", "", "", fmt.Errorf("unsupported remote storage scheme in URI %q: expected s3:// or gs://", uri)
	}
}

// S3Provider implements RemoteStorageProvider for Amazon S3.
type S3Provider struct {
	// BaseURL overrides the remote endpoint, primarily used for testing with httptest.Server.
	BaseURL string
	// HTTPClient is the HTTP client used for requests.
	HTTPClient *http.Client
}

// NewS3Provider creates a new S3Provider.
func NewS3Provider() *S3Provider {
	return &S3Provider{
		HTTPClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// Scheme implements RemoteStorageProvider.
func (p *S3Provider) Scheme() string { return "s3" }

// ReadObject fetches the object from S3.
func (p *S3Provider) ReadObject(ctx context.Context, uri string) ([]byte, error) {
	data, _, _, err := p.ReadObjectConditional(ctx, uri, "")
	return data, err
}

// ReadObjectConditional fetches the object from S3, sending If-None-Match when
// etag is non-empty. A 304 response reports notModified.
func (p *S3Provider) ReadObjectConditional(ctx context.Context, uri, etag string) ([]byte, string, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", false, err
	}

	_, bucket, key, err := ParseRemoteURI(uri)
	if err != nil {
		return nil, "", false, err
	}

	var reqURL string
	if p.BaseURL != "" {
		reqURL = fmt.Sprintf("%s/%s/%s", strings.TrimSuffix(p.BaseURL, "/"), bucket, key)
	} else {
		// Verify environment credentials for live calls.
		accessKey := os.Getenv("AWS_ACCESS_KEY_ID")
		if accessKey == "" {
			return nil, "", false, fmt.Errorf("missing AWS credentials: AWS_ACCESS_KEY_ID is not set in environment (offline fallback)")
		}
		reqURL = fmt.Sprintf("https://%s.s3.amazonaws.com/%s", bucket, key)
	}

	client := p.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, "", false, fmt.Errorf("creating S3 request for %s: %w", uri, err)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if p.BaseURL == "" {
		req.Header.Set("User-Agent", "stellar-focus")
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", false, fmt.Errorf("fetching %s from S3: %w", uri, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		return nil, etag, true, nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", false, fmt.Errorf("%s: %w", uri, ErrNotFound)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, "", false, fmt.Errorf("S3 request for %s failed with status %d", uri, resp.StatusCode)
	}

	data, err := readBody(resp.Body, uri)
	if err != nil {
		return nil, "", false, fmt.Errorf("reading %s from S3: %w", uri, err)
	}
	return data, resp.Header.Get("ETag"), false, nil
}

// GCSProvider implements RemoteStorageProvider for Google Cloud Storage.
type GCSProvider struct {
	// BaseURL overrides the remote endpoint, primarily used for testing with httptest.Server.
	BaseURL string
	// HTTPClient is the HTTP client used for requests.
	HTTPClient *http.Client
}

// NewGCSProvider creates a new GCSProvider.
func NewGCSProvider() *GCSProvider {
	return &GCSProvider{
		HTTPClient: &http.Client{Timeout: 30 * time.Second},
	}
}

// Scheme implements RemoteStorageProvider.
func (p *GCSProvider) Scheme() string { return "gs" }

// ReadObject fetches the object from Google Cloud Storage.
func (p *GCSProvider) ReadObject(ctx context.Context, uri string) ([]byte, error) {
	data, _, _, err := p.ReadObjectConditional(ctx, uri, "")
	return data, err
}

// ReadObjectConditional fetches the object from GCS, sending If-None-Match
// when etag is non-empty. A 304 response reports notModified.
func (p *GCSProvider) ReadObjectConditional(ctx context.Context, uri, etag string) ([]byte, string, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, "", false, err
	}

	_, bucket, key, err := ParseRemoteURI(uri)
	if err != nil {
		return nil, "", false, err
	}

	var reqURL string
	if p.BaseURL != "" {
		reqURL = fmt.Sprintf("%s/%s/%s", strings.TrimSuffix(p.BaseURL, "/"), bucket, key)
	} else {
		// Verify environment credentials for live calls.
		credPath := os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")
		if credPath == "" {
			return nil, "", false, fmt.Errorf("missing Google Cloud credentials: GOOGLE_APPLICATION_CREDENTIALS is not set in environment (offline fallback)")
		}
		reqURL = fmt.Sprintf("https://storage.googleapis.com/%s/%s", bucket, key)
	}

	client := p.HTTPClient
	if client == nil {
		client = http.DefaultClient
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, "", false, fmt.Errorf("creating GCS request for %s: %w", uri, err)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if p.BaseURL == "" {
		req.Header.Set("User-Agent", "stellar-focus")
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, "", false, fmt.Errorf("fetching %s from GCS: %w", uri, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		return nil, etag, true, nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", false, fmt.Errorf("%s: %w", uri, ErrNotFound)
	}
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusPartialContent {
		return nil, "", false, fmt.Errorf("GCS request for %s failed with status %d", uri, resp.StatusCode)
	}

	data, err := readBody(resp.Body, uri)
	if err != nil {
		return nil, "", false, fmt.Errorf("reading %s from GCS: %w", uri, err)
	}
	return data, resp.Header.Get("ETag"), false, nil
}

// DispatchRemoteProvider returns the appropriate RemoteStorageProvider for uri.
func DispatchRemoteProvider(uri string) (RemoteStorageProvider, error) {
	switch {
	case strings.HasPrefix(uri, "s3://"):
		return NewS3Provider(), nil
	case strings.HasPrefix(uri, "gs://"):
		return NewGCSProvider(), nil
	default:
		return nil, fmt.Errorf("unsupported remote storage scheme in %s: expected s3:// or gs://", uri)
	}
}

// RemoteCacheOptions configures the cache used for remote objects.
type RemoteCacheOptions struct {
	// Dir is the cache root; empty means DefaultCacheDir.
	Dir string
	// TTL is how long an entry is fresh; zero or less means DefaultCacheTTL.
	TTL time.Duration
	// NoCache disables both cache reads and cache writes.
	NoCache bool
	// Warnf receives cache-layer warnings, such as a failed write. When nil,
	// warnings go to the standard logger.
	Warnf func(format string, args ...any)
}

// FetchRemoteWithCache retrieves an object via provider, saving it to cacheDir (.focus/cache) on demand.
//
// The cache entry carries a SHA-256 hash, size, timestamp and ETag, and is
// written atomically. Damaged or truncated entries are treated as misses and
// refetched.
func FetchRemoteWithCache(ctx context.Context, provider RemoteStorageProvider, uri string, cacheDir string) ([]byte, error) {
	return FetchRemoteWithCacheWithOptions(ctx, provider, uri, RemoteCacheOptions{Dir: cacheDir})
}

// FetchRemoteWithCacheWithOptions is FetchRemoteWithCache with explicit cache
// options: a TTL, a temporary bypass (--no-cache), and a warning sink.
func FetchRemoteWithCacheWithOptions(ctx context.Context, provider RemoteStorageProvider, uri string, opts RemoteCacheOptions) ([]byte, error) {
	if opts.Warnf == nil {
		opts.Warnf = func(format string, args ...any) {
			log.Printf("focus: "+format, args...)
		}
	}
	dir := opts.Dir
	if dir == "" {
		dir = DefaultCacheDir
	}

	// Stable cache key based on URI hash.
	sum := sha256.Sum256([]byte(uri))
	key := hex.EncodeToString(sum[:16])

	var cache *Cache
	var prevMeta CacheObject
	var prevData []byte
	havePrev := false
	if !opts.NoCache {
		cache = NewCache(filepath.Join(dir, "remote"), opts.TTL)
		if _, data, ok := cache.GetObject(key); ok {
			return data, nil
		}
		if meta, data, ok := cache.GetObjectIgnoringTTL(key); ok {
			prevMeta, prevData, havePrev = meta, data, true
		} else if meta, ok := cache.PeekObjectMeta(key); ok {
			// Metadata may outlive a damaged data file; keep the ETag for a
			// conditional revalidation.
			prevMeta = meta
		}
	}

	var data []byte
	var etag string
	var notModified bool
	if cond, ok := provider.(ConditionalRemoteStorageProvider); ok {
		reqETag := ""
		if havePrev {
			reqETag = prevMeta.ETag
		}
		var err error
		data, etag, notModified, err = cond.ReadObjectConditional(ctx, uri, reqETag)
		if err != nil {
			return nil, err
		}
		if notModified && !havePrev {
			// The server says not modified but we no longer have a valid
			// copy; fetch it unconditionally.
			data, etag, notModified, err = cond.ReadObjectConditional(ctx, uri, "")
			if err != nil {
				return nil, err
			}
			if notModified {
				return nil, fmt.Errorf("fetching %s: server returned 304 without a cached copy", uri)
			}
		}
	} else {
		var err error
		data, err = provider.ReadObject(ctx, uri)
		if err != nil {
			return nil, err
		}
	}

	if notModified {
		data = prevData
		if etag == "" {
			etag = prevMeta.ETag
		}
	}

	if cache != nil {
		meta := CacheObject{URI: uri, ETag: etag}
		if err := cache.PutObject(key, meta, data); err != nil {
			opts.Warnf("remote cache write for %s failed: %v", uri, err)
		}
	}

	return data, nil
}
