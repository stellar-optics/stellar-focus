package capture

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/klauspost/compress/zstd"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// DatastoreConfigFile is the configuration object SEP-54 requires at the root
// of a data lake. It records the network, the compression format and the
// batch and partition sizes a client needs to build object keys.
const DatastoreConfigFile = ".config.json"

// defaultDatastoreConfig is used for data lakes written before .config.json
// existed (Galexie before v23.0.0). Their objects end in .xdr.zstd instead of
// .xdr.zst, and the client is expected to supply its own sizes; one ledger
// per batch and 64,000 batches per partition are the defaults Galexie uses.
var defaultDatastoreConfig = DatastoreConfig{
	Compression:         "zstd",
	LedgersPerBatch:     1,
	BatchesPerPartition: 64000,
}

// DatastoreConfig is the SEP-54 data lake configuration stored in
// .config.json at the root of a data store.
type DatastoreConfig struct {
	// NetworkPassphrase is the passphrase of the network that produced
	// the ledgers.
	NetworkPassphrase string `json:"networkPassphrase"`
	// Version is the configuration schema version, e.g. "1.0".
	Version string `json:"version,omitempty"`
	// Compression is the algorithm used for batch objects. Only "zstd" is
	// defined by SEP-54.
	Compression string `json:"compression"`
	// LedgersPerBatch is how many ledgers each batch object holds.
	LedgersPerBatch uint32 `json:"ledgersPerBatch"`
	// BatchesPerPartition is how many batch objects each partition
	// directory holds. A value of 1 means partitions are omitted.
	BatchesPerPartition uint32 `json:"batchesPerPartition"`
}

// DatastoreSource captures transactions and ledger headers from a Galexie
// SEP-54 data lake — the compressed LedgerCloseMetaBatch objects that Galexie
// writes to GCS, S3 or a filesystem.
//
// A data lake is addressed by a root path or URI:
//
//	/path/to/ledgers
//	gs://bucket/prefix/to/ledgers
//	s3://bucket/prefix/to/ledgers
//
// The root is the <ledgers-path> from SEP-54: the directory that holds
// .config.json and the partition directories. Batches are fetched on demand
// and decoded LedgerCloseMeta values are cached in memory; remote objects are
// also cached on disk under DefaultCacheDir, so a range query reads each
// batch object once.
//
// Like ArchivalSource, a data lake is laid out by ledger rather than indexed
// by transaction hash. Use TransactionInLedger, or FetchTransaction with the
// ledger a fixture recorded; Transaction alone returns ErrLedgerRequired.
type DatastoreSource struct {
	root     string
	isRemote bool
	network  string
	provider RemoteStorageProvider
	cacheDir string
	mu       sync.Mutex
	layout   *datastoreLayout
	ledgers  map[uint32]xdr.LedgerCloseMeta
}

// datastoreLayout is the loaded configuration plus whether the store uses
// the legacy pre-v23 .xdr.zstd extension.
type datastoreLayout struct {
	config DatastoreConfig
	legacy bool
}

// NewDatastoreSource returns a Source backed by the SEP-54 data lake at root.
//
// root may be a filesystem path, a file:// URL, or an s3:// or gs:// URI. The
// source reports NetworkCustom until .config.json supplies a passphrase the
// library recognises, or ForNetwork names the network.
func NewDatastoreSource(root string) *DatastoreSource {
	raw := strings.TrimPrefix(strings.TrimSpace(root), "file://")
	src := &DatastoreSource{
		root:     strings.TrimRight(raw, "/"),
		network:  NetworkCustom,
		cacheDir: DefaultCacheDir,
		ledgers:  make(map[uint32]xdr.LedgerCloseMeta),
	}
	if IsRemoteURI(raw) {
		src.isRemote = true
		src.root = strings.TrimRight(raw, "/")
	} else if raw != "" {
		src.root = filepath.Clean(raw)
	}
	// Local config is cheap to read, so the network name is available
	// before the first fetch. A missing or broken file is reported by
	// Config when the source is actually used.
	if !src.isRemote && src.root != "" {
		if layout, err := src.readLocalLayout(src.root); err == nil {
			src.layout = layout
			src.network = datastoreNetworkName(layout.config.NetworkPassphrase)
		}
	}
	return src
}

// WithRemoteProvider overrides the remote storage provider, e.g. for tests
// with an in-process HTTP server.
func (s *DatastoreSource) WithRemoteProvider(provider RemoteStorageProvider) *DatastoreSource {
	out := s.clone()
	out.provider = provider
	return out
}

// WithCacheDir overrides the local cache directory for downloaded remote
// objects.
func (s *DatastoreSource) WithCacheDir(dir string) *DatastoreSource {
	out := s.clone()
	if dir != "" {
		out.cacheDir = dir
	}
	return out
}

// ForNetwork returns a copy of the source that reports the given network
// name in provenance, for a data store whose passphrase is not recognised or
// is absent from .config.json.
func (s *DatastoreSource) ForNetwork(networkName string) *DatastoreSource {
	out := s.clone()
	out.network = NormalizeNetwork(networkName)
	return out
}

// clone returns a copy with independent caches and configuration, so a
// configured variant does not share mutable state with its parent.
func (s *DatastoreSource) clone() *DatastoreSource {
	return &DatastoreSource{
		root:     s.root,
		isRemote: s.isRemote,
		network:  s.network,
		provider: s.provider,
		cacheDir: s.cacheDir,
		layout:   s.layout,
		ledgers:  make(map[uint32]xdr.LedgerCloseMeta),
	}
}

// Name implements Source.
func (s *DatastoreSource) Name() string { return "datastore" }

// Network implements Source. It is the network named in .config.json when
// its passphrase is recognised, NetworkCustom otherwise, or the value given
// to ForNetwork.
func (s *DatastoreSource) Network() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.network != "" && s.network != NetworkCustom {
		return s.network
	}
	if s.layout != nil {
		if name := datastoreNetworkName(s.layout.config.NetworkPassphrase); name != NetworkCustom {
			return name
		}
	}
	if s.network != "" {
		return s.network
	}
	return NetworkCustom
}

// Endpoint implements Source, reporting the data lake root.
func (s *DatastoreSource) Endpoint() string { return s.root }

// NetworkPassphrase implements NetworkPassphraseSource by reading
// networkPassphrase from the store's .config.json.
func (s *DatastoreSource) NetworkPassphrase(ctx context.Context) (string, error) {
	cfg, err := s.Config(ctx)
	if err != nil {
		return "", err
	}
	return cfg.NetworkPassphrase, nil
}

// Config returns the data lake configuration, reading .config.json the first
// time it is called. A store without the file is treated as a pre-v23 data
// lake with Galexie's default sizes.
func (s *DatastoreSource) Config(ctx context.Context) (DatastoreConfig, error) {
	if err := ctx.Err(); err != nil {
		return DatastoreConfig{}, err
	}
	s.mu.Lock()
	if s.layout != nil {
		cfg := s.layout.config
		s.mu.Unlock()
		return cfg, nil
	}
	s.mu.Unlock()

	var layout *datastoreLayout
	var err error
	if s.isRemote {
		layout, err = s.readRemoteLayout(ctx)
	} else {
		layout, err = s.readLocalLayout(s.root)
	}
	if err != nil {
		return DatastoreConfig{}, err
	}

	s.mu.Lock()
	if s.layout == nil {
		s.layout = layout
	}
	cfg := s.layout.config
	if s.network == "" || s.network == NetworkCustom {
		if name := datastoreNetworkName(cfg.NetworkPassphrase); name != NetworkCustom {
			s.network = name
		}
	}
	s.mu.Unlock()
	return cfg, nil
}

func (s *DatastoreSource) readLocalLayout(root string) (*datastoreLayout, error) {
	path := filepath.Join(root, DatastoreConfigFile)
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return &datastoreLayout{config: defaultDatastoreConfig, legacy: true}, nil
		}
		return nil, fmt.Errorf("reading datastore config %s: %w", path, err)
	}
	return parseDatastoreLayout(data, path)
}

func (s *DatastoreSource) readRemoteLayout(ctx context.Context) (*datastoreLayout, error) {
	uri := s.root + "/" + DatastoreConfigFile
	data, err := s.readObject(ctx, uri)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return &datastoreLayout{config: defaultDatastoreConfig, legacy: true}, nil
		}
		return nil, err
	}
	return parseDatastoreLayout(data, uri)
}

func parseDatastoreLayout(data []byte, path string) (*datastoreLayout, error) {
	var cfg DatastoreConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("parsing datastore config %s: %w", path, err)
	}
	if cfg.Compression == "" {
		cfg.Compression = "zstd"
	}
	if !strings.EqualFold(cfg.Compression, "zstd") {
		return nil, fmt.Errorf("datastore config %s: compression %q is not supported (SEP-54 defines zstd)", path, cfg.Compression)
	}
	if cfg.LedgersPerBatch == 0 {
		return nil, fmt.Errorf("datastore config %s: ledgersPerBatch must be positive", path)
	}
	if cfg.BatchesPerPartition == 0 {
		return nil, fmt.Errorf("datastore config %s: batchesPerPartition must be positive", path)
	}
	return &datastoreLayout{config: cfg, legacy: false}, nil
}

// datastoreNetworkName maps a passphrase back to a network name focus
// records, or NetworkCustom when it is not one of the known networks.
func datastoreNetworkName(passphrase string) string {
	if passphrase == "" {
		return NetworkCustom
	}
	for name, known := range golden.KnownPassphrasesMap() {
		if known == passphrase {
			return name
		}
	}
	return NetworkCustom
}

// DatastoreKey returns the SEP-54 object key, relative to the <ledgers-path>
// root, for the batch that holds sequence. For example, with one ledger per
// batch and 64,000 batches per partition, ledger 50,000,000 maps to
// FD054DFF--49984000-50047999/FD050F7F--50000000.xdr.zst.
func DatastoreKey(cfg DatastoreConfig, sequence uint32) string {
	start, end := datastoreBatchBounds(cfg, sequence)
	partitionStart, partitionEnd := datastorePartitionBounds(cfg, sequence)
	name := datastoreBatchName(start, end)

	if cfg.BatchesPerPartition <= 1 {
		return name
	}
	dir := fmt.Sprintf("%08X--%d-%d", math.MaxUint32-partitionStart, partitionStart, partitionEnd)
	return dir + "/" + name
}

// DatastorePartitionKey returns the partition directory for sequence, or an
// empty string when partitions are omitted.
func DatastorePartitionKey(cfg DatastoreConfig, sequence uint32) string {
	if cfg.BatchesPerPartition <= 1 {
		return ""
	}
	start, end := datastorePartitionBounds(cfg, sequence)
	return fmt.Sprintf("%08X--%d-%d", math.MaxUint32-start, start, end)
}

// datastoreBatchBounds returns the inclusive ledger range of the batch that
// holds sequence.
func datastoreBatchBounds(cfg DatastoreConfig, sequence uint32) (uint32, uint32) {
	size := uint64(cfg.LedgersPerBatch)
	if size == 0 {
		size = 1
	}
	start := (uint64(sequence) / size) * size
	end := start + size - 1
	if end > math.MaxUint32 {
		end = math.MaxUint32
	}
	return uint32(start), uint32(end)
}

// datastorePartitionBounds returns the inclusive ledger range of the
// partition that holds sequence.
func datastorePartitionBounds(cfg DatastoreConfig, sequence uint32) (uint32, uint32) {
	perBatch := uint64(cfg.LedgersPerBatch)
	if perBatch == 0 {
		perBatch = 1
	}
	perPartition := uint64(cfg.BatchesPerPartition)
	if perPartition == 0 {
		perPartition = 1
	}
	span := perBatch * perPartition
	start := (uint64(sequence) / span) * span
	end := start + span - 1
	if end > math.MaxUint32 {
		end = math.MaxUint32
	}
	return uint32(start), uint32(end)
}

func datastoreBatchName(start, end uint32) string {
	if start == end {
		return fmt.Sprintf("%08X--%d.xdr.zst", math.MaxUint32-start, start)
	}
	return fmt.Sprintf("%08X--%d-%d.xdr.zst", math.MaxUint32-start, start, end)
}

// alternateExtension returns the pre-v23 spelling of a batch key.
func alternateExtension(key string) string {
	switch {
	case strings.HasSuffix(key, ".xdr.zst"):
		return strings.TrimSuffix(key, ".xdr.zst") + ".xdr.zstd"
	case strings.HasSuffix(key, ".xdr.zstd"):
		return strings.TrimSuffix(key, ".xdr.zstd") + ".xdr.zst"
	default:
		return ""
	}
}

// objectBytes reads one data lake object, local or remote.
func (s *DatastoreSource) objectBytes(ctx context.Context, key string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !s.isRemote {
		path := filepath.Join(s.root, filepath.FromSlash(key))
		return readDatastoreFile(path)
	}
	return s.readObject(ctx, s.root+"/"+key)
}

func readDatastoreFile(path string) ([]byte, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%s: %w", path, ErrNotFound)
		}
		return nil, fmt.Errorf("reading datastore object %s: %w", path, err)
	}
	return data, nil
}

// readObject fetches a remote object, using the on-disk cache when the
// provider was not overridden with a local server.
func (s *DatastoreSource) readObject(ctx context.Context, uri string) ([]byte, error) {
	provider := s.provider
	if provider == nil {
		var err error
		provider, err = datastoreRemoteProvider(uri)
		if err != nil {
			return nil, err
		}
	}
	return FetchRemoteWithCache(ctx, provider, uri, s.cacheDir)
}

// datastoreRemoteProvider picks the S3 or GCS provider and allows anonymous
// access, because public data lakes such as the AWS Open Data ledger store
// need no credentials. Credentials are still used when present.
func datastoreRemoteProvider(uri string) (RemoteStorageProvider, error) {
	provider, err := DispatchRemoteProvider(uri)
	if err != nil {
		return nil, err
	}
	switch p := provider.(type) {
	case *S3Provider:
		p.Anonymous = true
	case *GCSProvider:
		p.Anonymous = true
	}
	return provider, nil
}

// LedgerHeaderAt implements LedgerHeaderSource, returning the header of
// sequence as a LedgerHeaderHistoryEntry record.
func (s *DatastoreSource) LedgerHeaderAt(ctx context.Context, sequence uint32) (Record, error) {
	meta, err := s.ReadLedger(ctx, sequence)
	if err != nil {
		return Record{}, err
	}
	header, ok := ledgerCloseMetaHeader(meta)
	if !ok {
		return Record{}, fmt.Errorf("ledger %d: close meta carries no header", sequence)
	}
	encoded, err := xdr.MarshalBase64(header)
	if err != nil {
		return Record{}, fmt.Errorf("encoding ledger header %d: %w", sequence, err)
	}
	return Record{
		Name:        "ledger-header",
		Type:        "LedgerHeaderHistoryEntry",
		XDR:         encoded,
		Ledger:      sequence,
		Description: fmt.Sprintf("header of ledger %d", sequence),
	}, nil
}

// ReadLedger returns the LedgerCloseMeta of one ledger, reading and caching
// the batch object that holds it.
func (s *DatastoreSource) ReadLedger(ctx context.Context, sequence uint32) (xdr.LedgerCloseMeta, error) {
	if err := ctx.Err(); err != nil {
		return xdr.LedgerCloseMeta{}, err
	}
	if sequence == 0 {
		return xdr.LedgerCloseMeta{}, fmt.Errorf("ledger 0: %w", ErrNotFound)
	}

	s.mu.Lock()
	if meta, ok := s.ledgers[sequence]; ok {
		s.mu.Unlock()
		return meta, nil
	}
	s.mu.Unlock()

	cfg, err := s.Config(ctx)
	if err != nil {
		return xdr.LedgerCloseMeta{}, err
	}

	key, batch, err := s.loadBatch(ctx, cfg, sequence)
	if err != nil {
		return xdr.LedgerCloseMeta{}, err
	}

	s.mu.Lock()
	for _, meta := range batch.LedgerCloseMetas {
		seq, ok := ledgerCloseMetaSequence(meta)
		if ok {
			s.ledgers[seq] = meta
		}
	}
	meta, ok := s.ledgers[sequence]
	s.mu.Unlock()

	if !ok {
		return xdr.LedgerCloseMeta{}, fmt.Errorf(
			"ledger %d: %w (batch %s holds ledgers %d-%d)",
			sequence, ErrNotFound, key, batch.StartSequence, batch.EndSequence)
	}
	return meta, nil
}

// loadBatch locates, reads and decodes the batch that holds sequence.
func (s *DatastoreSource) loadBatch(ctx context.Context, cfg DatastoreConfig, sequence uint32) (string, *xdr.LedgerCloseMetaBatch, error) {
	key := DatastoreKey(cfg, sequence)
	alt := alternateExtension(key)
	var candidates []string
	if s.layout != nil && s.layout.legacy {
		candidates = []string{alt, key}
	} else {
		candidates = []string{key, alt}
	}

	var lastErr error
	var resolved string
	var data []byte
	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		raw, err := s.objectBytes(ctx, candidate)
		if err == nil {
			resolved = candidate
			data = raw
			break
		}
		lastErr = err
		if !errors.Is(err, ErrNotFound) {
			return "", nil, err
		}
	}

	// A filesystem store may use different batch sizes from the defaults
	// (for example an older store without .config.json), so fall back to
	// finding the object by the ledger range in its name.
	if data == nil && !s.isRemote {
		if path, err := findLocalDatastoreBatch(s.root, sequence); err == nil {
			raw, readErr := readDatastoreFile(path)
			if readErr == nil {
				rel, relErr := filepath.Rel(s.root, path)
				if relErr == nil {
					resolved = filepath.ToSlash(rel)
				} else {
					resolved = path
				}
				data = raw
			} else {
				lastErr = readErr
			}
		}
	}
	if data == nil {
		if lastErr == nil {
			lastErr = fmt.Errorf("%s: %w", key, ErrNotFound)
		}
		return "", nil, fmt.Errorf("ledger %d: %w", sequence, lastErr)
	}

	batch, err := decodeDatastoreBatch(data)
	if err != nil {
		return "", nil, fmt.Errorf("decoding datastore batch %s: %w", resolved, err)
	}
	if batch.StartSequence > batch.EndSequence {
		return "", nil, fmt.Errorf(
			"datastore batch %s has start %d after end %d", resolved, batch.StartSequence, batch.EndSequence)
	}
	if sequence < uint32(batch.StartSequence) || sequence > uint32(batch.EndSequence) {
		return "", nil, fmt.Errorf(
			"datastore batch %s holds ledgers %d-%d, not ledger %d",
			resolved, batch.StartSequence, batch.EndSequence, sequence)
	}
	return resolved, batch, nil
}

// decodeDatastoreBatch decompresses a SEP-54 batch and decodes its XDR.
func decodeDatastoreBatch(data []byte) (*xdr.LedgerCloseMetaBatch, error) {
	decoder, err := zstd.NewReader(nil, zstd.WithDecoderMaxMemory(256<<20))
	if err != nil {
		return nil, fmt.Errorf("initializing zstd decoder: %w", err)
	}
	defer decoder.Close()

	raw, err := decoder.DecodeAll(data, nil)
	if err != nil {
		return nil, fmt.Errorf("decompressing zstd: %w", err)
	}
	var batch xdr.LedgerCloseMetaBatch
	if err := xdr.SafeUnmarshal(raw, &batch); err != nil {
		return nil, fmt.Errorf("decoding LedgerCloseMetaBatch: %w", err)
	}
	return &batch, nil
}

// findLocalDatastoreBatch walks a local data lake for an object whose name
// says it holds sequence. It is the fallback for stores whose object names
// do not match the configured or default batch size.
func findLocalDatastoreBatch(root string, sequence uint32) (string, error) {
	var found string
	walkErr := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // skip unreadable entries and keep walking
		}
		if entry.IsDir() {
			return nil
		}
		start, end, ok := parseDatastoreBatchName(entry.Name())
		if !ok {
			return nil
		}
		if sequence >= start && sequence <= end {
			found = path
			return fs.SkipAll
		}
		return nil
	})
	if walkErr != nil && !errors.Is(walkErr, fs.SkipAll) {
		return "", walkErr
	}
	if found == "" {
		return "", fmt.Errorf("no batch file for ledger %d under %s", sequence, root)
	}
	return found, nil
}

// parseDatastoreBatchName reads the ledger range encoded in a SEP-54 batch
// object name, e.g. FFFFFF9B--100.xdr.zst or FFFFFF9B--100-101.xdr.zst.
func parseDatastoreBatchName(name string) (uint32, uint32, bool) {
	base := strings.TrimSuffix(strings.TrimSuffix(name, ".xdr.zst"), ".xdr.zstd")
	idx := strings.Index(base, "--")
	if idx < 0 {
		return 0, 0, false
	}
	rangePart := base[idx+2:]
	parts := strings.Split(rangePart, "-")
	switch len(parts) {
	case 1:
		seq, err := strconv.ParseUint(parts[0], 10, 32)
		if err != nil {
			return 0, 0, false
		}
		return uint32(seq), uint32(seq), true
	case 2:
		start, err1 := strconv.ParseUint(parts[0], 10, 32)
		end, err2 := strconv.ParseUint(parts[1], 10, 32)
		if err1 != nil || err2 != nil || end < start {
			return 0, 0, false
		}
		return uint32(start), uint32(end), true
	default:
		return 0, 0, false
	}
}

// ReadLedgerRange returns the LedgerCloseMeta of every ledger in the
// inclusive range start through end, in ascending sequence order.
//
// Batches are read once and cached, so a range that spans many ledgers in
// one batch object fetches that object once. A ledger missing from the store
// is an error wrapping ErrNotFound.
func (s *DatastoreSource) ReadLedgerRange(ctx context.Context, start, end uint32) ([]xdr.LedgerCloseMeta, error) {
	if start == 0 {
		return nil, fmt.Errorf("a ledger range needs a first ledger of at least 1")
	}
	if end < start {
		return nil, fmt.Errorf("ledger range end %d is before start %d", end, start)
	}
	out := make([]xdr.LedgerCloseMeta, 0, uint64(end)-uint64(start)+1)
	for sequence := start; ; sequence++ {
		meta, err := s.ReadLedger(ctx, sequence)
		if err != nil {
			return nil, fmt.Errorf("reading ledger %d: %w", sequence, err)
		}
		out = append(out, meta)
		if sequence == end || sequence == math.MaxUint32 {
			break
		}
	}
	return out, nil
}

// Transaction implements Source. A SEP-54 data lake is not indexed by
// transaction hash, so it reports ErrLedgerRequired; see
// TransactionInLedger.
func (s *DatastoreSource) Transaction(_ context.Context, hash string) ([]Record, error) {
	return nil, fmt.Errorf("transaction %s: a SEP-54 datastore is not indexed by hash: %w",
		hash, ErrLedgerRequired)
}

// TransactionInLedger implements LedgerTransactionSource, reading the
// envelope, result and meta of a transaction from the batch for ledger.
func (s *DatastoreSource) TransactionInLedger(ctx context.Context, hash string, ledger uint32) ([]Record, error) {
	if ledger == 0 {
		return s.Transaction(ctx, hash)
	}
	want, err := hex.DecodeString(hash)
	if err != nil || len(want) != 32 {
		return nil, fmt.Errorf("transaction hash %q is not 64 hex characters", hash)
	}
	hash = strings.ToLower(hash)

	meta, err := s.ReadLedger(ctx, ledger)
	if err != nil {
		return nil, err
	}
	passphrase, err := s.NetworkPassphrase(ctx)
	if err != nil {
		return nil, err
	}
	if passphrase == "" {
		return nil, fmt.Errorf("the datastore does not record its network passphrase, " +
			"which is needed to find a transaction by hash")
	}

	results := ledgerCloseMetaResults(meta)

	var foundEnvelope *xdr.TransactionEnvelope
	for _, env := range ledgerCloseMetaEnvelopes(meta) {
		got, err := network.HashTransactionInEnvelope(env, passphrase)
		if err != nil {
			continue
		}
		if hex.EncodeToString(got[:]) != hash {
			continue
		}
		envCopy := env
		foundEnvelope = &envCopy
		break
	}
	if foundEnvelope == nil {
		return nil, fmt.Errorf("transaction %s: %w (not in ledger %d of the datastore)", hash, ErrNotFound, ledger)
	}

	encodedEnvelope, err := xdr.MarshalBase64(*foundEnvelope)
	if err != nil {
		return nil, fmt.Errorf("encoding envelope: %w", err)
	}
	out := []Record{{
		Name:        "envelope",
		Type:        "TransactionEnvelope",
		XDR:         encodedEnvelope,
		Ledger:      ledger,
		TxHash:      hash,
		Description: fmt.Sprintf("envelope of transaction %s", hash),
	}}

	entry, ok := results[hash]
	if !ok {
		return out, nil
	}
	encodedResult, err := xdr.MarshalBase64(entry.result.Result)
	if err != nil {
		return nil, fmt.Errorf("encoding result: %w", err)
	}
	out = append(out, Record{
		Name:        "result",
		Type:        "TransactionResult",
		XDR:         encodedResult,
		Ledger:      ledger,
		TxHash:      hash,
		Description: fmt.Sprintf("result of transaction %s", hash),
	})
	if entry.meta != nil {
		encodedMeta, err := xdr.MarshalBase64(*entry.meta)
		if err != nil {
			return nil, fmt.Errorf("encoding transaction meta: %w", err)
		}
		out = append(out, Record{
			Name:        "meta",
			Type:        "TransactionMeta",
			XDR:         encodedMeta,
			Ledger:      ledger,
			TxHash:      hash,
			Description: fmt.Sprintf("meta of transaction %s", hash),
		})
	}
	return out, nil
}

// LedgerEntry implements Source. A SEP-54 data lake holds ledger close
// metadata, not a ledger entry index, so it cannot answer a key lookup.
func (s *DatastoreSource) LedgerEntry(_ context.Context, key string) ([]Record, error) {
	return nil, fmt.Errorf("ledger key %s: a SEP-54 datastore holds ledger close meta, not a ledger entry index: %w",
		key, errors.ErrUnsupported)
}

// ledgerCloseMetaHeader returns the header a LedgerCloseMeta carries, for
// whichever version it is.
func ledgerCloseMetaHeader(meta xdr.LedgerCloseMeta) (xdr.LedgerHeaderHistoryEntry, bool) {
	switch {
	case meta.V0 != nil:
		return meta.V0.LedgerHeader, true
	case meta.V1 != nil:
		return meta.V1.LedgerHeader, true
	case meta.V2 != nil:
		return meta.V2.LedgerHeader, true
	default:
		return xdr.LedgerHeaderHistoryEntry{}, false
	}
}

// ledgerCloseMetaSequence returns the sequence number of a close meta.
func ledgerCloseMetaSequence(meta xdr.LedgerCloseMeta) (uint32, bool) {
	header, ok := ledgerCloseMetaHeader(meta)
	if !ok {
		return 0, false
	}
	return uint32(header.Header.LedgerSeq), true
}

// ledgerCloseMetaEnvelopes returns every transaction envelope in a close
// meta's transaction set, for legacy, sequential and parallel phases.
func ledgerCloseMetaEnvelopes(meta xdr.LedgerCloseMeta) []xdr.TransactionEnvelope {
	switch {
	case meta.V0 != nil:
		return append([]xdr.TransactionEnvelope(nil), meta.V0.TxSet.Txs...)
	case meta.V1 != nil:
		return generalizedTxSetEnvelopes(meta.V1.TxSet)
	case meta.V2 != nil:
		return generalizedTxSetEnvelopes(meta.V2.TxSet)
	default:
		return nil
	}
}

// generalizedTxSetEnvelopes lists every envelope in a generalized
// transaction set.
func generalizedTxSetEnvelopes(set xdr.GeneralizedTransactionSet) []xdr.TransactionEnvelope {
	v1, ok := set.GetV1TxSet()
	if !ok {
		return nil
	}
	var out []xdr.TransactionEnvelope
	for _, phase := range v1.Phases {
		if phase.V0Components != nil {
			for _, component := range *phase.V0Components {
				if component.TxsMaybeDiscountedFee != nil {
					out = append(out, component.TxsMaybeDiscountedFee.Txs...)
				}
			}
		}
		if parallel, ok := phase.GetParallelTxsComponent(); ok {
			for _, stage := range parallel.ExecutionStages {
				for _, cluster := range stage {
					out = append(out, cluster...)
				}
			}
		}
	}
	return out
}

// datastoreTxResult is one transaction's result and meta inside a ledger.
type datastoreTxResult struct {
	result xdr.TransactionResultPair
	meta   *xdr.TransactionMeta
}

// ledgerCloseMetaResults maps each transaction hash in a ledger to its
// result and meta.
func ledgerCloseMetaResults(meta xdr.LedgerCloseMeta) map[string]datastoreTxResult {
	out := make(map[string]datastoreTxResult)
	switch {
	case meta.V0 != nil:
		for _, tp := range meta.V0.TxProcessing {
			applyMeta := tp.TxApplyProcessing
			out[hex.EncodeToString(tp.Result.TransactionHash[:])] = datastoreTxResult{
				result: tp.Result,
				meta:   &applyMeta,
			}
		}
	case meta.V1 != nil:
		for _, tp := range meta.V1.TxProcessing {
			applyMeta := tp.TxApplyProcessing
			out[hex.EncodeToString(tp.Result.TransactionHash[:])] = datastoreTxResult{
				result: tp.Result,
				meta:   &applyMeta,
			}
		}
	case meta.V2 != nil:
		for _, tp := range meta.V2.TxProcessing {
			applyMeta := tp.TxApplyProcessing
			out[hex.EncodeToString(tp.Result.TransactionHash[:])] = datastoreTxResult{
				result: tp.Result,
				meta:   &applyMeta,
			}
		}
	}
	return out
}
