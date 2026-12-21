package capture

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// FileSource replays transactions and ledger entries from a directory of
// XDR dumps, so fixtures can be captured and verified with no network at
// all — on an air-gapped CI runner, say, or offline.
//
// A transaction is read from up to three files named by its hash:
//
//	{hash}.envelope.xdr
//	{hash}.result.xdr
//	{hash}.meta.xdr
//
// and a ledger entry from one file named by its key:
//
//	{encoded_key}.entry.xdr
//
// where encoded_key is the base64 LedgerKey in URL-safe base64, so the name
// holds no path separator (see LedgerEntryFileName).
//
// Each file holds either the base64 XDR, as RPC returns it, or the raw XDR
// bytes. Files that are missing are skipped, so a dump with only an envelope
// serves only an envelope.
type FileSource struct {
	dir            string
	network        string
	isRemote       bool
	remoteProvider RemoteStorageProvider
	cacheDir       string
	cacheTTL       time.Duration
	noCache        bool
	warnf          func(format string, args ...any)
}

// NewFileSource returns a Source that reads XDR dumps from dir.
// If dir starts with s3:// or gs://, FileSource operates as a remote reader,
// downloading objects to .focus/cache/ on demand.
//
// The source reports NetworkCustom until ForNetwork names the network the
// dumps were taken from.
func NewFileSource(dir string) *FileSource {
	if IsRemoteURI(dir) {
		// One provider per source, so credentials are looked up once. The
		// URI is already known to have a supported scheme.
		//nolint:errcheck // see above.
		provider, _ := DispatchRemoteProvider(dir)
		return &FileSource{
			dir:            strings.TrimSuffix(dir, "/"),
			network:        NetworkCustom,
			isRemote:       true,
			remoteProvider: provider,
			cacheDir:       DefaultCacheDir,
		}
	}
	return &FileSource{dir: filepath.Clean(dir), network: NetworkCustom, cacheDir: DefaultCacheDir}
}

// IsRemoteURI reports whether uri specifies an s3:// or gs:// cloud bucket.
func IsRemoteURI(uri string) bool {
	return strings.HasPrefix(uri, "s3://") || strings.HasPrefix(uri, "gs://")
}

// WithRemoteProvider overrides the remote storage provider (e.g. for testing with mock servers).
func (s *FileSource) WithRemoteProvider(provider RemoteStorageProvider) *FileSource {
	out := *s
	out.remoteProvider = provider
	return &out
}

// WithCacheDir overrides the local cache directory for remote downloads.
func (s *FileSource) WithCacheDir(dir string) *FileSource {
	out := *s
	out.cacheDir = dir
	return &out
}

// WithCacheTTL sets how long a cached remote object stays fresh.
func (s *FileSource) WithCacheTTL(ttl time.Duration) *FileSource {
	out := *s
	out.cacheTTL = ttl
	return &out
}

// WithNoCache disables reading and writing the remote object cache.
func (s *FileSource) WithNoCache(disabled bool) *FileSource {
	out := *s
	out.noCache = disabled
	return &out
}

// WithCacheWarning routes cache-layer warnings to warnf.
func (s *FileSource) WithCacheWarning(warnf func(format string, args ...any)) *FileSource {
	out := *s
	out.warnf = warnf
	return &out
}

// ForNetwork returns a copy of the source that reports the given network,
// which is recorded in the provenance of anything captured from it.
func (s *FileSource) ForNetwork(network string) *FileSource {
	out := *s
	out.network = network
	return &out
}

// Name implements Source.
func (s *FileSource) Name() string { return "file" }

// Network implements Source.
func (s *FileSource) Network() string { return s.network }

// Endpoint implements Source, reporting the directory the dumps are read
// from.
func (s *FileSource) Endpoint() string { return s.dir }

// fileSourceParts are the transaction parts a dump may hold, in the order
// RPCSource returns them.
var fileSourceParts = []struct {
	name, xdrType string
}{
	{"envelope", "TransactionEnvelope"},
	{"result", "TransactionResult"},
	{"meta", "TransactionMeta"},
}

// Transaction implements Source, reading the envelope, result and meta
// dumped for hash.
func (s *FileSource) Transaction(ctx context.Context, hash string) ([]Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if decoded, err := hex.DecodeString(hash); err != nil || len(decoded) != 32 {
		return nil, fmt.Errorf("transaction hash %q is not 64 hex characters", hash)
	}
	hash = strings.ToLower(hash)

	var out []Record
	for _, part := range fileSourceParts {
		var payload string
		var err error
		fileName := hash + "." + part.name + ".xdr"
		if s.isRemote {
			payload, err = s.readRemoteXDR(ctx, s.dir+"/"+fileName)
		} else {
			path := filepath.Join(s.dir, fileName)
			payload, err = readXDRFile(path)
		}
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		out = append(out, Record{
			Name:        part.name,
			Type:        part.xdrType,
			XDR:         payload,
			TxHash:      hash,
			Description: fmt.Sprintf("%s of transaction %s", part.name, hash),
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("transaction %s: %w (no %s.{envelope,result,meta}.xdr in %s)",
			hash, ErrNotFound, hash, s.dir)
	}
	return out, nil
}

// LedgerEntry implements Source, reading the entry dumped for key.
func (s *FileSource) LedgerEntry(ctx context.Context, key string) ([]Record, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	name, err := LedgerEntryFileName(key)
	if err != nil {
		return nil, err
	}
	var payload string
	if s.isRemote {
		payload, err = s.readRemoteXDR(ctx, s.dir+"/"+name)
	} else {
		path := filepath.Join(s.dir, name)
		payload, err = readXDRFile(path)
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("ledger key %s: %w (no %s in %s)", key, ErrNotFound, name, s.dir)
	}
	if err != nil {
		return nil, err
	}
	// A dump holds either a whole LedgerEntry or, from older tooling, only its
	// LedgerEntryData; the stricter whole-entry decode decides which.
	var entry xdr.LedgerEntry
	if xdr.SafeUnmarshalBase64(payload, &entry) == nil {
		return []Record{{
			Name:        "entry",
			Type:        typeLedgerEntry,
			XDR:         payload,
			Ledger:      uint32(entry.LastModifiedLedgerSeq),
			LedgerKey:   key,
			Description: "ledger entry " + key,
		}}, nil
	}
	return []Record{{
		Name:        "entry",
		Type:        typeLedgerEntryData,
		XDR:         payload,
		LedgerKey:   key,
		Description: "ledger entry " + key,
	}}, nil
}

func (s *FileSource) readRemoteXDR(ctx context.Context, uri string) (string, error) {
	data, err := FetchRemoteWithCacheWithOptions(ctx, s.remoteProvider, uri, RemoteCacheOptions{
		Dir:     s.cacheDir,
		TTL:     s.cacheTTL,
		NoCache: s.noCache,
		Warnf:   s.warnf,
	})
	if err != nil {
		return "", err
	}
	return parseXDRBytes(data, uri)
}

func parseXDRBytes(data []byte, path string) (string, error) {
	text := strings.TrimSpace(string(data))
	if text == "" {
		return "", fmt.Errorf("%s is empty", path)
	}
	if _, err := base64.StdEncoding.DecodeString(text); err == nil {
		return text, nil
	}
	return base64.StdEncoding.EncodeToString(data), nil
}

// LedgerEntryFileName returns the name FileSource reads a ledger entry from:
// the base64 key in URL-safe base64, followed by ".entry.xdr". The file holds
// a whole LedgerEntry, or only its LedgerEntryData as older dumps do.
func LedgerEntryFileName(key string) (string, error) {
	if _, err := base64.StdEncoding.DecodeString(key); err != nil {
		return "", fmt.Errorf("ledger key %q is not base64: %w", key, err)
	}
	return base64URLSafe.Replace(key) + ".entry.xdr", nil
}

// base64URLSafe turns standard base64 into its URL- and filename-safe form.
var base64URLSafe = strings.NewReplacer("+", "-", "/", "_")

// readXDRFile reads one dump, returning its payload as base64 XDR whether
// the file held base64 text or raw bytes.
func readXDRFile(path string) (string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		return "", fmt.Errorf("reading %s: %w", path, err)
	}
	return parseXDRBytes(data, path)
}
