package capture_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/fakesource"
	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// contractEntry is a persistent contract-data entry and its key, holding val.
func contractEntry(t *testing.T, val uint32) (entry, key string) {
	t.Helper()
	contract := xdr.ContractId{1, 2, 3}
	address := xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &contract}
	sym := xdr.ScSymbol("counter")
	k := xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}
	v := xdr.Uint32(val)
	data := xdr.LedgerEntryData{
		Type: xdr.LedgerEntryTypeContractData,
		ContractData: &xdr.ContractDataEntry{
			Contract: address, Key: k, Durability: xdr.ContractDataDurabilityPersistent,
			Val: xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: &v},
		},
	}
	entry, err := xdr.MarshalBase64(xdr.LedgerEntry{LastModifiedLedgerSeq: 40, Data: data})
	if err != nil {
		t.Fatal(err)
	}
	lk, err := data.LedgerKey()
	if err != nil {
		t.Fatal(err)
	}
	key, err = xdr.MarshalBase64(lk)
	if err != nil {
		t.Fatal(err)
	}
	return entry, key
}

func entrySource(key, entry string, liveUntil uint32) *fakesource.Source {
	src := fakesource.New(capture.NetworkTestnet, "https://fake.example")
	src.Entries[key] = []capture.Record{{
		Name: "entry", Type: "LedgerEntry", XDR: entry, Ledger: 40, LedgerKey: key, LiveUntilLedger: liveUntil,
	}}
	return src
}

// captureEntry captures key from src and returns the fixture.
func captureEntry(t *testing.T, src capture.Source, key string) *golden.Fixture {
	t.Helper()
	records, err := src.LedgerEntry(context.Background(), key)
	if err != nil {
		t.Fatalf("LedgerEntry() error = %v", err)
	}
	fixtures, err := capture.Capture(context.Background(), src, records, time.Unix(0, 0))
	if err != nil {
		t.Fatalf("Capture() error = %v", err)
	}
	return fixtures[0]
}

func TestCaptureRecordsTheLedgerKeyAndTTL(t *testing.T) {
	t.Parallel()

	entry, key := contractEntry(t, 1)
	f := captureEntry(t, entrySource(key, entry, 1234), key)
	if f.Type != "LedgerEntry" || f.Captured.LedgerKey != key || f.Captured.LiveUntilLedger != 1234 {
		t.Errorf("fixture = %s with provenance %+v, want a LedgerEntry with its key and TTL", f.Type, f.Captured)
	}
}

// TestVerifyLedgerEntry covers a ledger-entry fixture against a changed
// network: TTL drift, data drift, both, and an old data-only fixture.
func TestVerifyLedgerEntry(t *testing.T) {
	t.Parallel()

	entry, key := contractEntry(t, 1)
	changed, _ := contractEntry(t, 2)
	oldData := func(t *testing.T) *golden.Fixture {
		t.Helper()
		reduced, err := capture.EntryDataRecords([]capture.Record{{Type: "LedgerEntry", XDR: entry}})
		if err != nil {
			t.Fatal(err)
		}
		// A fixture from before keys and TTLs were recorded.
		return &golden.Fixture{Type: reduced[0].Type, XDR: reduced[0].XDR, Captured: &golden.Provenance{Network: capture.NetworkTestnet}}
	}

	tests := []struct {
		name     string
		fixture  func(t *testing.T) *golden.Fixture
		now      *fakesource.Source
		wantTTL  string
		wantDiff bool
	}{
		{
			name:    "unchanged",
			fixture: func(t *testing.T) *golden.Fixture { return captureEntry(t, entrySource(key, entry, 1234), key) },
			now:     entrySource(key, entry, 1234),
		},
		{
			name:    "ttl extended",
			fixture: func(t *testing.T) *golden.Fixture { return captureEntry(t, entrySource(key, entry, 1234), key) },
			now:     entrySource(key, entry, 5678),
			wantTTL: "ttl changed: 1234 -> 5678",
		},
		{
			name:     "data changed",
			fixture:  func(t *testing.T) *golden.Fixture { return captureEntry(t, entrySource(key, entry, 1234), key) },
			now:      entrySource(key, changed, 1234),
			wantDiff: true,
		},
		{
			name:     "both changed",
			fixture:  func(t *testing.T) *golden.Fixture { return captureEntry(t, entrySource(key, entry, 1234), key) },
			now:      entrySource(key, changed, 5678),
			wantTTL:  "ttl changed: 1234 -> 5678",
			wantDiff: true,
		},
		{name: "old LedgerEntryData fixture", fixture: oldData, now: entrySource(key, entry, 5678)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			res := capture.Verify(context.Background(), tc.now, "entry.golden.json", tc.fixture(t))
			if res.Err != nil {
				t.Fatalf("Verify() error = %v", res.Err)
			}
			gotTTL := ""
			if res.TTLChange != nil {
				gotTTL = res.TTLChange.String()
			}
			if gotTTL != tc.wantTTL || (res.Diff != nil) != tc.wantDiff {
				t.Errorf("ttl = %q, diff = %v; want %q, %v", gotTTL, res.Diff != nil, tc.wantTTL, tc.wantDiff)
			}
			if res.Match != (tc.wantTTL == "" && !tc.wantDiff) {
				t.Errorf("Match = %v", res.Match)
			}
		})
	}
}

func TestVerifyReportsAGoneLedgerEntry(t *testing.T) {
	t.Parallel()

	entry, key := contractEntry(t, 1)
	f := captureEntry(t, entrySource(key, entry, 1234), key)
	res := capture.Verify(context.Background(), fakesource.New(capture.NetworkTestnet, ""), "entry.golden.json", f)
	if res.Err == nil || !strings.Contains(res.Err.Error(), key) {
		t.Errorf("Verify() error = %v, want the missing key named", res.Err)
	}
}

func TestEntryDataRecordsKeepsTheOldForm(t *testing.T) {
	t.Parallel()

	entry, _ := contractEntry(t, 1)
	other := capture.Record{Type: "TransactionEnvelope", XDR: "unchanged"}
	got, err := capture.EntryDataRecords([]capture.Record{{Type: "LedgerEntry", XDR: entry}, other})
	if err != nil {
		t.Fatalf("EntryDataRecords() error = %v", err)
	}
	var data xdr.LedgerEntryData
	if got[0].Type != "LedgerEntryData" || xdr.SafeUnmarshalBase64(got[0].XDR, &data) != nil {
		t.Errorf("record = %+v, want the LedgerEntryData", got[0])
	}
	if got[1] != other {
		t.Errorf("a record that is not a ledger entry changed: %+v", got[1])
	}
}

// TestFileSourceTellsAWholeEntryFromItsData reads the same entry dumped in
// both forms under the one LedgerEntryFileName.
func TestFileSourceTellsAWholeEntryFromItsData(t *testing.T) {
	t.Parallel()

	entry, key := contractEntry(t, 1)
	reduced, err := capture.EntryDataRecords([]capture.Record{{Type: "LedgerEntry", XDR: entry}})
	if err != nil {
		t.Fatal(err)
	}
	name, err := capture.LedgerEntryFileName(key)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ payload, wantType string }{
		{payload: entry, wantType: "LedgerEntry"},
		{payload: reduced[0].XDR, wantType: "LedgerEntryData"},
	} {
		t.Run(tc.wantType, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, name), []byte(tc.payload), 0o600); err != nil {
				t.Fatal(err)
			}
			records, err := capture.NewFileSource(dir).LedgerEntry(context.Background(), key)
			if err != nil {
				t.Fatalf("LedgerEntry() error = %v", err)
			}
			if records[0].Type != tc.wantType || records[0].LedgerKey != key {
				t.Errorf("record = %+v, want a %s with its key", records[0], tc.wantType)
			}
		})
	}
}
