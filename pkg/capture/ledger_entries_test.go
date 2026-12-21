package capture_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

type batchSource struct {
	batched [][]string
	entries map[string][]capture.Record
}

func (s *batchSource) Name() string     { return "fake" }
func (s *batchSource) Network() string  { return capture.NetworkTestnet }
func (s *batchSource) Endpoint() string { return "https://fake.example" }
func (s *batchSource) Transaction(context.Context, string) ([]capture.Record, error) {
	return nil, errors.New("not used")
}
func (s *batchSource) LedgerEntry(context.Context, string) ([]capture.Record, error) {
	return nil, capture.ErrNotFound
}
func (s *batchSource) LedgerEntries(_ context.Context, keys []string) (map[string][]capture.Record, error) {
	s.batched = append(s.batched, append([]string(nil), keys...))
	out := make(map[string][]capture.Record, len(keys))
	for _, key := range keys {
		out[key] = s.entries[key]
	}
	return out, nil
}

func TestFetchLedgerEntriesUsesBatchedSource(t *testing.T) {
	src := &batchSource{entries: map[string][]capture.Record{"k1": {{Name: "entry", Type: "LedgerEntryData", XDR: "AAA="}}}}
	got, err := capture.FetchLedgerEntries(context.Background(), src, []string{"k1", "missing"})
	if err != nil {
		t.Fatalf("FetchLedgerEntries: %v", err)
	}
	if len(src.batched) != 1 {
		t.Fatalf("batched calls = %d, want 1", len(src.batched))
	}
	if len(got["k1"]) != 1 {
		t.Fatalf("k1 records = %d, want 1", len(got["k1"]))
	}
	if got["missing"] != nil {
		t.Fatalf("missing key should map to nil, got %v", got["missing"])
	}
}
