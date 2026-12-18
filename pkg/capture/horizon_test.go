package capture

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ledger_entries" {
			t.Errorf("path = %q, want /ledger_entries", r.URL.Path)
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"records":[{"data_xdr":"entry","last_modified_ledger":42}]}`))
	}))
	defer srv.Close()

	src := NewHorizonSource(NetworkTestnet, srv.URL, testTimeout)
	got, err := src.LedgerEntry(context.Background(), "key")
	if err != nil {
		t.Fatalf("LedgerEntry() error = %v", err)
	}
	if len(got) != 1 || got[0].Type != "LedgerEntryData" || got[0].Ledger != 42 {
		t.Fatalf("unexpected ledger entry: %#v", got)
	}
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
