package capture

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// testTimeout bounds HTTP calls to the local test servers. Tests assert
// behaviour, not latency, so it is generous enough for a loaded runner with
// the race detector on.
const testTimeout = 30 * time.Second

func TestHorizonSourceTransaction(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/transactions/abc123" {
			// t.Fatal must not be called off the test goroutine: report and fail the request.
			t.Errorf("path = %q, want /transactions/abc123", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"envelope_xdr":"env","result_xdr":"res","result_meta_xdr":"meta","ledger":123}`))
	}))
	defer srv.Close()

	src := NewHorizonSource(NetworkTestnet, srv.URL, testTimeout)
	got, err := src.Transaction(context.Background(), "abc123")
	if err != nil {
		t.Fatalf("Transaction() error = %v", err)
	}
	if len(got) != 3 {
		t.Fatalf("len(Transaction()) = %d, want 3", len(got))
	}
	if got[0].Type != "TransactionEnvelope" || got[1].Type != "TransactionResult" || got[2].Type != "TransactionMeta" {
		t.Fatalf("unexpected record types: %#v", got)
	}
	if got[0].Ledger != 123 || got[0].TxHash != "abc123" {
		t.Fatalf("record provenance = %#v", got[0])
	}
}

func TestHorizonSourceLedgerEntry(t *testing.T) {
	t.Parallel()

	data, ext := horizonTrustline(t)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ledger_entries" {
			t.Errorf("path = %q, want /ledger_entries", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		_, _ = fmt.Fprintf(w, `{"records":[{"data_xdr":%q,"ext_xdr":%q,"last_modified_ledger":42,"live_until_ledger_seq":9000}]}`,
			data, ext)
	}))
	defer srv.Close()

	src := NewHorizonSource(NetworkTestnet, srv.URL, testTimeout)
	got, err := src.LedgerEntry(context.Background(), "key")
	if err != nil {
		t.Fatalf("LedgerEntry() error = %v", err)
	}
	if len(got) != 1 || got[0].Type != "LedgerEntry" || got[0].Ledger != 42 ||
		got[0].LiveUntilLedger != 9000 || got[0].LedgerKey != "key" {
		t.Fatalf("unexpected ledger entry: %#v", got)
	}
	var entry xdr.LedgerEntry
	if err := xdr.SafeUnmarshalBase64(got[0].XDR, &entry); err != nil {
		t.Fatalf("the record is not a LedgerEntry: %v", err)
	}
	if entry.LastModifiedLedgerSeq != 42 || entry.Ext.V1 == nil || entry.Ext.V1.SponsoringId == nil {
		t.Errorf("entry = %+v, want ledger 42 and the sponsoring extension", entry)
	}
}

// horizonTrustline is a trustline's data and a sponsoring extension, as an
// endpoint would send them.
func horizonTrustline(t *testing.T) (data, ext string) {
	t.Helper()
	account := xdr.MustAddress("GBRPYHIL2CI3FNQ4BXLFMNDLFJUNPU2HY3ZMFSHONUCEOASW7QC7OX2H")
	sponsor := xdr.MustAddress("GAAZI4TCR3TY5OJHCTJC2A4QSY6CJWJH5IAJTGKIN2ER7LBNVKOCCWN7")
	data, err := xdr.MarshalBase64(xdr.LedgerEntryData{
		Type: xdr.LedgerEntryTypeTrustline,
		TrustLine: &xdr.TrustLineEntry{
			AccountId: account,
			Asset:     xdr.MustNewCreditAsset("USDC", sponsor.Address()).ToTrustLineAsset(),
			Limit:     100,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	ext, err = xdr.MarshalBase64(xdr.LedgerEntryExt{V: 1, V1: &xdr.LedgerEntryExtensionV1{SponsoringId: &sponsor}})
	if err != nil {
		t.Fatal(err)
	}
	return data, ext
}

func TestHorizonSourceTransactionNotFound(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.NotFoundHandler())
	defer srv.Close()

	_, err := NewHorizonSource(NetworkTestnet, srv.URL, testTimeout).Transaction(context.Background(), "missing")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Transaction() error = %v, want ErrNotFound", err)
	}
}

func TestHorizonSourceRejectsHTTPError(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
	}))
	defer srv.Close()

	// Use MaxRetries:0 so the first (and only) 502 response is returned
	// immediately without retrying; we want to verify the error body is
	// propagated, not that retry exhaustion produces a timeout.
	src := NewHorizonSourceWithRetry(NetworkTestnet, srv.URL, testTimeout,
		RetryConfig{MaxRetries: 0})
	_, err := src.Transaction(context.Background(), "abc123")
	if err == nil || !strings.Contains(err.Error(), "upstream unavailable") {
		t.Fatalf("Transaction() error = %v, want upstream response body", err)
	}
}

func TestHorizonSourceRejectsMalformedTransaction(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("{"))
	}))
	defer srv.Close()

	_, err := NewHorizonSource(NetworkTestnet, srv.URL, testTimeout).Transaction(context.Background(), "abc123")
	if err == nil || !strings.Contains(err.Error(), "decode horizon transaction") {
		t.Fatalf("Transaction() error = %v, want decode error", err)
	}
}

func TestHorizonSourceHonoursCancelledContext(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := NewHorizonSource(NetworkTestnet, srv.URL, testTimeout).Transaction(ctx, "abc123")
	if err == nil {
		t.Fatal("Transaction() succeeded with a cancelled context")
	}
}

// metaOnlySource answers Transaction with a single meta record, standing in
// for the RPC source a Horizon capture reads meta from.
type metaOnlySource struct{ calls int }

func (s *metaOnlySource) Name() string     { return "soroban-rpc" }
func (s *metaOnlySource) Network() string  { return NetworkTestnet }
func (s *metaOnlySource) Endpoint() string { return "https://rpc.example" }
func (s *metaOnlySource) LedgerEntry(context.Context, string) ([]Record, error) {
	return nil, ErrNotFound
}
func (s *metaOnlySource) Transaction(_ context.Context, hash string) ([]Record, error) {
	s.calls++
	return []Record{{Name: "meta", Type: "TransactionMeta", XDR: "rpc-meta", TxHash: hash}}, nil
}

// recordedHorizonServer serves a transaction response recorded from Horizon
// 30 on testnet (no result_meta_xdr) and Horizon's root.
func recordedHorizonServer(t *testing.T) (*httptest.Server, string, *int) {
	t.Helper()
	payload, err := os.ReadFile(filepath.Join("testdata", "horizon_transaction_v30.json"))
	if err != nil {
		t.Fatalf("reading recorded response: %v", err)
	}
	var tx struct {
		Hash string `json:"hash"`
	}
	if err := json.Unmarshal(payload, &tx); err != nil {
		t.Fatalf("decoding recorded response: %v", err)
	}
	rootCalls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			rootCalls++
			_, _ = w.Write([]byte(`{"horizon_version":"30.0.0","network_passphrase":"Test SDF Network ; September 2015","current_protocol_version":30}`))
		case "/transactions/" + tx.Hash:
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, tx.Hash, &rootCalls
}

func TestHorizonSourceRecordedTransactionWithoutMeta(t *testing.T) {
	t.Parallel()
	srv, hash, _ := recordedHorizonServer(t)

	src := NewHorizonSource(NetworkTestnet, srv.URL, testTimeout)
	got, err := src.Transaction(context.Background(), hash)
	if err != nil {
		t.Fatalf("Transaction() error = %v", err)
	}
	var types []string
	for _, rec := range got {
		types = append(types, rec.Type)
		if rec.Ledger != 6318531 || rec.TxHash != hash {
			t.Errorf("record %s provenance = ledger %d, hash %s", rec.Name, rec.Ledger, rec.TxHash)
		}
	}
	if want := "TransactionEnvelope,TransactionResult"; strings.Join(types, ",") != want {
		t.Fatalf("record types = %v, want %s (Horizon 30 returns no meta)", types, want)
	}

	// The real payloads decode, and the passphrase comes from Horizon's root.
	fixtures, err := Capture(context.Background(), src, got, time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatalf("Capture() error = %v", err)
	}
	if fixtures[0].Captured == nil || fixtures[0].Captured.NetworkPassphrase != "Test SDF Network ; September 2015" {
		t.Errorf("fixture provenance = %+v, want the server's passphrase", fixtures[0].Captured)
	}
}

func TestHorizonSourceReadsMissingMetaFromMetaSource(t *testing.T) {
	t.Parallel()
	srv, hash, _ := recordedHorizonServer(t)

	meta := &metaOnlySource{}
	src := NewHorizonSource(NetworkTestnet, srv.URL, testTimeout).WithMetaSource(meta)
	got, err := src.Transaction(context.Background(), hash)
	if err != nil {
		t.Fatalf("Transaction() error = %v", err)
	}
	if meta.calls != 1 {
		t.Fatalf("meta source called %d times, want 1", meta.calls)
	}
	var metaXDR string
	for _, rec := range got {
		if rec.Type == "TransactionMeta" {
			metaXDR = rec.XDR
			if rec.Ledger != 6318531 {
				t.Errorf("meta ledger = %d, want Horizon's 6318531", rec.Ledger)
			}
		}
	}
	if metaXDR != "rpc-meta" {
		t.Fatalf("meta = %q, want the meta source's", metaXDR)
	}
}

func TestHorizonSourcePrefersHorizonMeta(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"envelope_xdr":"env","result_xdr":"res","result_meta_xdr":"horizon-meta","ledger":7}`))
	}))
	defer srv.Close()

	meta := &metaOnlySource{}
	got, err := NewHorizonSource(NetworkTestnet, srv.URL, testTimeout).WithMetaSource(meta).
		Transaction(context.Background(), "abc123")
	if err != nil {
		t.Fatalf("Transaction() error = %v", err)
	}
	if meta.calls != 0 || got[2].XDR != "horizon-meta" {
		t.Fatalf("meta source called %d times, meta = %q; want Horizon's meta and no call", meta.calls, got[2].XDR)
	}
}

func TestHorizonSourceNetworkPassphraseComesFromTheServer(t *testing.T) {
	t.Parallel()
	srv, _, rootCalls := recordedHorizonServer(t)

	src := NewHorizonSource("standalone", srv.URL, testTimeout)
	for i := 0; i < 2; i++ {
		got, err := src.NetworkPassphrase(context.Background())
		if err != nil {
			t.Fatalf("NetworkPassphrase() error = %v", err)
		}
		if got != "Test SDF Network ; September 2015" {
			t.Fatalf("NetworkPassphrase() = %q, want the server's", got)
		}
	}
	if *rootCalls != 1 {
		t.Errorf("root fetched %d times, want once (cached)", *rootCalls)
	}
}
