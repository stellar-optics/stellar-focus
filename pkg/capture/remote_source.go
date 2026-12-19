package capture

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// RemoteStorageProvider is the abstraction for fetching XDR dumps from remote cloud storage.
type RemoteStorageProvider interface {
	// Scheme returns the URI scheme this provider handles ("s3" or "gs").
	Scheme() string
	// ReadObject downloads or retrieves the object at the given URI.
	ReadObject(ctx context.Context, uri string) ([]byte, error)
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

// S3Provider implements RemoteStorageProvider for Amazon S3 and
// S3-compatible stores.
//
// Requests are signed with AWS_ACCESS_KEY_ID, AWS_SECRET_ACCESS_KEY and, if
// set, AWS_SESSION_TOKEN. AWS_REGION (or AWS_DEFAULT_REGION) picks the region,
// and AWS_ENDPOINT_URL a compatible store such as MinIO or R2.
type S3Provider struct {
	// BaseURL overrides the endpoint, taking precedence over
	// AWS_ENDPOINT_URL. Requests to it are signed only if credentials are set.
	BaseURL string
	// HTTPClient is the HTTP client used for requests.
	HTTPClient *http.Client
	// Anonymous reads public buckets without credentials. Setting
	// FOCUS_REMOTE_ANONYMOUS=true does the same.
	Anonymous bool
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	_, bucket, key, err := ParseRemoteURI(uri)
	if err != nil {
		return nil, err
	}

	region := cmp.Or(os.Getenv("AWS_REGION"), os.Getenv("AWS_DEFAULT_REGION"), "us-east-1")
	endpoint := cmp.Or(p.BaseURL, os.Getenv("AWS_ENDPOINT_URL"))
	var reqURL string
	switch {
	case endpoint != "":
		reqURL = fmt.Sprintf("%s/%s/%s", strings.TrimSuffix(endpoint, "/"), bucket, escapeObjectKey(key))
	case strings.Contains(bucket, "."):
		// A dotted bucket name does not match S3's wildcard certificate.
		reqURL = fmt.Sprintf("https://s3.%s.amazonaws.com/%s/%s", region, bucket, escapeObjectKey(key))
	default:
		reqURL = fmt.Sprintf("https://%s.s3.%s.amazonaws.com/%s", bucket, region, escapeObjectKey(key))
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating S3 request for %s: %w", uri, err)
	}
	req.Header.Set("User-Agent", "stellar-focus")

	credSource := "none (anonymous)"
	if !remoteAnonymous(p.Anonymous) {
		creds := awsCredentials{
			accessKey:    os.Getenv("AWS_ACCESS_KEY_ID"),
			secretKey:    os.Getenv("AWS_SECRET_ACCESS_KEY"),
			sessionToken: os.Getenv("AWS_SESSION_TOKEN"),
		}
		switch {
		case creds.accessKey != "" && creds.secretKey != "":
			// User-Agent is left unsigned: proxies may rewrite it.
			req.Header.Del("User-Agent")
			req.Header.Set("X-Amz-Content-Sha256", emptyPayloadHash)
			signV4(req, creds, region, "s3", time.Now())
			req.Header.Set("User-Agent", "stellar-focus")
			credSource = "the AWS_ACCESS_KEY_ID environment variables"
		case p.BaseURL == "":
			return nil, fmt.Errorf("missing AWS credentials: set AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY, "+
				"or %s=true for a public bucket", remoteAnonymousEnv)
		}
	}

	return fetchObject(p.HTTPClient, req, "S3", uri, credSource)
}

// GCSProvider implements RemoteStorageProvider for Google Cloud Storage.
//
// Requests carry an OAuth access token from GOOGLE_OAUTH_ACCESS_TOKEN, the
// metadata server or gcloud, in that order.
type GCSProvider struct {
	// BaseURL overrides the remote endpoint, primarily used for testing with
	// httptest.Server. Only GOOGLE_OAUTH_ACCESS_TOKEN is sent to it.
	BaseURL string
	// HTTPClient is the HTTP client used for requests.
	HTTPClient *http.Client
	// Anonymous reads public buckets without credentials. Setting
	// FOCUS_REMOTE_ANONYMOUS=true does the same.
	Anonymous bool

	mu          sync.Mutex
	token       string
	tokenSource string
	tokenAt     time.Time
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	_, bucket, key, err := ParseRemoteURI(uri)
	if err != nil {
		return nil, err
	}

	base := cmp.Or(p.BaseURL, "https://storage.googleapis.com")
	reqURL := fmt.Sprintf("%s/%s/%s", strings.TrimSuffix(base, "/"), bucket, escapeObjectKey(key))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL, nil)
	if err != nil {
		return nil, fmt.Errorf("creating GCS request for %s: %w", uri, err)
	}
	req.Header.Set("User-Agent", "stellar-focus")

	credSource := "none (anonymous)"
	if !remoteAnonymous(p.Anonymous) {
		token, source := os.Getenv("GOOGLE_OAUTH_ACCESS_TOKEN"), "GOOGLE_OAUTH_ACCESS_TOKEN"
		if p.BaseURL == "" {
			if token, source, err = p.accessToken(ctx); err != nil {
				return nil, err
			}
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
			credSource = source
		}
	}

	return fetchObject(p.HTTPClient, req, "GCS", uri, credSource)
}

// accessToken reuses a token for a few minutes, so a batch does not run
// gcloud once per object.
func (p *GCSProvider) accessToken(ctx context.Context) (string, string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.token == "" || time.Since(p.tokenAt) > 5*time.Minute {
		token, source, err := gcsToken(ctx)
		if err != nil {
			return "", "", err
		}
		p.token, p.tokenSource, p.tokenAt = token, source, time.Now()
	}
	return p.token, p.tokenSource, nil
}

// fetchObject sends req and maps the response status to an error.
func fetchObject(client *http.Client, req *http.Request, store, uri, credSource string) ([]byte, error) {
	if client == nil {
		client = http.DefaultClient
	}
	if req.Header.Get("Authorization") != "" {
		// A redirect would carry credentials elsewhere, and a SigV4
		// signature does not survive one.
		signed := *client
		signed.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		client = &signed
	}

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching %s from %s: %w", uri, store, err)
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusOK, http.StatusPartialContent:
		return io.ReadAll(resp.Body)
	case http.StatusNotFound:
		return nil, fmt.Errorf("%s: %w", uri, ErrNotFound)
	case http.StatusUnauthorized, http.StatusForbidden:
		return nil, fmt.Errorf("%s: %w (HTTP %d, credentials: %s)", uri, ErrAccessDenied, resp.StatusCode, credSource)
	default:
		return nil, fmt.Errorf("%s request for %s failed with status %d", store, uri, resp.StatusCode)
	}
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

// FetchRemoteWithCache retrieves an object via provider, saving it to cacheDir (.focus/cache) on demand.
func FetchRemoteWithCache(ctx context.Context, provider RemoteStorageProvider, uri string, cacheDir string) ([]byte, error) {
	if cacheDir == "" {
		cacheDir = DefaultCacheDir
	}

	// Stable cache file based on URI hash.
	sum := sha256.Sum256([]byte(uri))
	cacheKey := hex.EncodeToString(sum[:16])
	cacheFile := filepath.Join(cacheDir, "remote", cacheKey+".xdr")

	if cached, err := os.ReadFile(cacheFile); err == nil && len(cached) > 0 {
		return cached, nil
	}

	data, err := provider.ReadObject(ctx, uri)
	if err != nil {
		return nil, err
	}

	// Persist to local cache. Caching is best-effort: a failed write only
	// means the next read fetches the object from the remote again.
	if err := os.MkdirAll(filepath.Dir(cacheFile), 0o755); err == nil {
		//nolint:errcheck // a cache write failure must not fail the read.
		os.WriteFile(cacheFile, data, 0o600)
	}

	return data, nil
}
