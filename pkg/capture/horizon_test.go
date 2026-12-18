package capture

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"
)

func TestHorizonSourceTransaction(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/transactions/abc123" {
			t.Fatalf("path = %q, want /transactions/abc123", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"envelope_xdr":"env","result_xdr":"res","result_meta_xdr":"meta","ledger":123}`))
	}))
	defer srv.Close()

	src := NewHorizonSource(NetworkTestnet, srv.URL, time.Second)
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
			t.Fatalf("path = %q, want /ledger_entries", r.URL.Path)
		}
		_, _ = fmt.Fprintf(w, `{"records":[{"data_xdr":%q,"ext_xdr":%q,"last_modified_ledger":42,"live_until_ledger_seq":9000}]}`,
			data, ext)
	}))
	defer srv.Close()

	src := NewHorizonSource(NetworkTestnet, srv.URL, time.Second)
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

	_, err := NewHorizonSource(NetworkTestnet, srv.URL, time.Second).Transaction(context.Background(), "missing")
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
	src := NewHorizonSourceWithRetry(NetworkTestnet, srv.URL, time.Second,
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

	_, err := NewHorizonSource(NetworkTestnet, srv.URL, time.Second).Transaction(context.Background(), "abc123")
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
	_, err := NewHorizonSource(NetworkTestnet, srv.URL, time.Second).Transaction(ctx, "abc123")
	if err == nil {
		t.Fatal("Transaction() succeeded with a cancelled context")
	}
}
