package capture_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

const (
	datastoreFixtureDir = "testdata/datastore"
	datastoreTxHash     = "5769bf37e8a34532ed6aa0a400f21584acd67bbff3b1b158f233a592103a5d5b"
)

func TestDatastoreKeyMatchesSEP54Examples(t *testing.T) {
	t.Parallel()

	pubnet := capture.DatastoreConfig{LedgersPerBatch: 1, BatchesPerPartition: 64000}
	got := capture.DatastoreKey(pubnet, 50000000)
	want := "FD054DFF--49984000-50047999/FD050F7F--50000000.xdr.zst"
	if got != want {
		t.Errorf("DatastoreKey(pubnet, 50000000) = %q, want %q", got, want)
	}

	batched := capture.DatastoreConfig{LedgersPerBatch: 2, BatchesPerPartition: 1}
	if got, want := capture.DatastoreKey(batched, 2), "FFFFFFFD--2-3.xdr.zst"; got != want {
		t.Errorf("DatastoreKey(one partition, ledger 2) = %q, want %q", got, want)
	}
	if got, want := capture.DatastoreKey(batched, 3), "FFFFFFFD--2-3.xdr.zst"; got != want {
		t.Errorf("DatastoreKey(batched, ledger 3) = %q, want %q", got, want)
	}
	single := capture.DatastoreConfig{LedgersPerBatch: 1, BatchesPerPartition: 1}
	if got, want := capture.DatastoreKey(single, 2), "FFFFFFFD--2.xdr.zst"; got != want {
		t.Errorf("DatastoreKey(single ledger batch, ledger 2) = %q, want %q", got, want)
	}
	if got := capture.DatastorePartitionKey(batched, 3); got != "" {
		t.Errorf("DatastorePartitionKey with one batch per partition = %q, want empty", got)
	}

	fixture := capture.DatastoreConfig{LedgersPerBatch: 1, BatchesPerPartition: 2}
	if got, want := capture.DatastoreKey(fixture, 100), "FFFFFF9B--100-101/FFFFFF9B--100.xdr.zst"; got != want {
		t.Errorf("DatastoreKey(fixture, 100) = %q, want %q", got, want)
	}
}

func TestDatastoreSourceReadsTheSampleFixture(t *testing.T) {
	t.Parallel()

	src := capture.NewDatastoreSource(datastoreFixtureDir)
	if src.Name() != "datastore" {
		t.Errorf("Name() = %q, want datastore", src.Name())
	}
	if src.Network() != capture.NetworkTestnet {
		t.Errorf("Network() = %q, want testnet", src.Network())
	}
	if src.Endpoint() != filepath.Clean(datastoreFixtureDir) {
		t.Errorf("Endpoint() = %q, want %q", src.Endpoint(), filepath.Clean(datastoreFixtureDir))
	}

	ctx := context.Background()
	cfg, err := src.Config(ctx)
	if err != nil {
		t.Fatalf("Config() error = %v", err)
	}
	if cfg.LedgersPerBatch != 1 || cfg.BatchesPerPartition != 2 {
		t.Errorf("Config() = %+v, want 1 ledger per batch and 2 batches per partition", cfg)
	}
	if cfg.NetworkPassphrase != network.TestNetworkPassphrase {
		t.Errorf("Config().NetworkPassphrase = %q, want testnet passphrase", cfg.NetworkPassphrase)
	}

	passphrase, err := src.NetworkPassphrase(ctx)
	if err != nil || passphrase != network.TestNetworkPassphrase {
		t.Errorf("NetworkPassphrase() = %q, %v", passphrase, err)
	}

	metas, err := src.ReadLedgerRange(ctx, 100, 101)
	if err != nil {
		t.Fatalf("ReadLedgerRange(100, 101) error = %v", err)
	}
	if len(metas) != 2 {
		t.Fatalf("ReadLedgerRange returned %d ledgers, want 2", len(metas))
	}
	for i, wantSeq := range []uint32{100, 101} {
		header := metas[i].V2.LedgerHeader.Header
		if uint32(header.LedgerSeq) != wantSeq {
			t.Errorf("metas[%d] has ledger sequence %d, want %d", i, header.LedgerSeq, wantSeq)
		}
	}

	headerRecord, err := src.LedgerHeaderAt(ctx, 100)
	if err != nil {
		t.Fatalf("LedgerHeaderAt(100) error = %v", err)
	}
	if headerRecord.Type != "LedgerHeaderHistoryEntry" || headerRecord.Ledger != 100 {
		t.Errorf("LedgerHeaderAt(100) = %+v", headerRecord)
	}
	var header xdr.LedgerHeaderHistoryEntry
	if err := xdr.SafeUnmarshalBase64(headerRecord.XDR, &header); err != nil {
		t.Fatalf("decoding header record: %v", err)
	}
	if uint32(header.Header.LedgerSeq) != 100 {
		t.Errorf("header record is for ledger %d, want 100", header.Header.LedgerSeq)
	}

	records, err := capture.FetchTransaction(ctx, src, datastoreTxHash, 100)
	if err != nil {
		t.Fatalf("FetchTransaction(..., 100) error = %v", err)
	}
	if len(records) != 3 {
		t.Fatalf("FetchTransaction returned %d records, want envelope, result and meta: %+v", len(records), records)
	}
	wantTypes := []string{"TransactionEnvelope", "TransactionResult", "TransactionMeta"}
	for i, want := range wantTypes {
		if records[i].Type != want {
			t.Errorf("records[%d].Type = %q, want %q", i, records[i].Type, want)
		}
		if records[i].Ledger != 100 || records[i].TxHash != datastoreTxHash {
			t.Errorf("records[%d] provenance = ledger %d hash %q", i, records[i].Ledger, records[i].TxHash)
		}
	}
	if env := decodeEnvelope(t, records[0].XDR); env.FeeBump == nil {
		t.Errorf("envelope record is not the expected fee-bump envelope: %+v", env)
	}
}

func TestDatastoreSourceRequiresALedgerToFindATransaction(t *testing.T) {
	t.Parallel()

	src := capture.NewDatastoreSource(datastoreFixtureDir)
	if _, err := src.Transaction(context.Background(), datastoreTxHash); !errors.Is(err, capture.ErrLedgerRequired) {
		t.Errorf("Transaction() error = %v, want ErrLedgerRequired", err)
	}

	_, err := src.TransactionInLedger(context.Background(), strings.Repeat("0", 64), 100)
	if !errors.Is(err, capture.ErrNotFound) {
		t.Errorf("TransactionInLedger(unknown hash) error = %v, want ErrNotFound", err)
	}
	if _, err := src.TransactionInLedger(context.Background(), "not-a-hash", 100); err == nil {
		t.Error("TransactionInLedger accepted a hash that is not a hash")
	}
	if _, err := src.TransactionInLedger(context.Background(), datastoreTxHash, 0); !errors.Is(err, capture.ErrLedgerRequired) {
		t.Errorf("TransactionInLedger(ledger 0) error = %v, want ErrLedgerRequired", err)
	}
}

func TestDatastoreSourceReportsMissingAndUnsupportedData(t *testing.T) {
	t.Parallel()

	src := capture.NewDatastoreSource(datastoreFixtureDir)
	if _, err := src.ReadLedger(context.Background(), 999); !errors.Is(err, capture.ErrNotFound) {
		t.Errorf("ReadLedger(999) error = %v, want ErrNotFound", err)
	}
	if _, err := src.ReadLedgerRange(context.Background(), 0, 1); err == nil {
		t.Error("ReadLedgerRange accepted a zero start ledger")
	}
	if _, err := src.ReadLedgerRange(context.Background(), 5, 4); err == nil {
		t.Error("ReadLedgerRange accepted an end before start")
	}
	if _, err := src.LedgerEntry(context.Background(), "AAAA"); !errors.Is(err, errors.ErrUnsupported) {
		t.Errorf("LedgerEntry() error = %v, want ErrUnsupported", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := src.ReadLedger(ctx, 100); !errors.Is(err, context.Canceled) {
		t.Errorf("ReadLedger(cancelled ctx) error = %v, want context.Canceled", err)
	}
}

func TestDatastoreSourceRemoteCachesBatches(t *testing.T) {
	t.Parallel()

	var requests atomic.Int64
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		const prefix = "/aws-public-blockchain/ledgers/testnet/"
		if !strings.HasPrefix(r.URL.Path, prefix) {
			http.NotFound(w, r)
			return
		}
		rel := strings.TrimPrefix(r.URL.Path, prefix)
		data, err := os.ReadFile(filepath.Join(datastoreFixtureDir, filepath.FromSlash(rel)))
		if err != nil {
			http.NotFound(w, r)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
	}))
	defer server.Close()

	cacheDir := t.TempDir()
	provider := &capture.S3Provider{BaseURL: server.URL, HTTPClient: server.Client()}
	src := capture.NewDatastoreSource("s3://aws-public-blockchain/ledgers/testnet").
		WithRemoteProvider(provider).
		WithCacheDir(cacheDir)

	ctx := context.Background()
	for i := 0; i < 2; i++ {
		meta, err := src.ReadLedger(ctx, 100)
		if err != nil {
			t.Fatalf("ReadLedger(100) call %d error = %v", i+1, err)
		}
		if uint32(meta.V2.LedgerHeader.Header.LedgerSeq) != 100 {
			t.Fatalf("ReadLedger(100) returned the wrong ledger")
		}
	}
	if _, err := src.ReadLedgerRange(ctx, 100, 101); err != nil {
		t.Fatalf("ReadLedgerRange error = %v", err)
	}

	// One config read, one batch for ledger 100, one batch for ledger 101.
	if got := requests.Load(); got != 3 {
		t.Errorf("remote requests = %d, want 3 (config and two batches, cached on repeat reads)", got)
	}
	files, err := os.ReadDir(filepath.Join(cacheDir, "remote"))
	if err != nil || len(files) < 3 {
		t.Errorf("expected cached objects under %s/remote: err=%v count=%d", cacheDir, err, len(files))
	}
}

func TestDatastoreSourceRemoteLegacyStoreWithoutConfig(t *testing.T) {
	t.Parallel()

	data, err := os.ReadFile(filepath.Join(datastoreFixtureDir, "FFFFFF9B--100-101", "FFFFFF9B--100.xdr.zst"))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// A pre-v23 store has no .config.json and uses .xdr.zstd names.
		if strings.HasSuffix(r.URL.Path, "FFFFFF9B--100.xdr.zstd") {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
			return
		}
		http.NotFound(w, r)
	}))
	defer server.Close()

	provider := &capture.GCSProvider{BaseURL: server.URL, HTTPClient: server.Client()}
	src := capture.NewDatastoreSource("gs://bucket/ledgers").
		WithRemoteProvider(provider).
		WithCacheDir(t.TempDir())

	if _, err := src.ReadLedger(context.Background(), 100); err != nil {
		t.Fatalf("ReadLedger(100) from legacy store error = %v", err)
	}
}
