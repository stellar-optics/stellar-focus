package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/fakesource"
	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// counterEntry is a contract-data entry and its key; the source serves it
// with liveUntil as its TTL.
func counterEntry(t *testing.T, liveUntil uint32) (*fakesource.Source, string) {
	t.Helper()
	contract := xdr.ContractId{4, 5, 6}
	sym := xdr.ScSymbol("counter")
	v := xdr.Uint32(7)
	data := xdr.LedgerEntryData{
		Type: xdr.LedgerEntryTypeContractData,
		ContractData: &xdr.ContractDataEntry{
			Contract:   xdr.ScAddress{Type: xdr.ScAddressTypeScAddressTypeContract, ContractId: &contract},
			Key:        xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym},
			Durability: xdr.ContractDataDurabilityPersistent,
			Val:        xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: &v},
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
	key, err := xdr.MarshalBase64(lk)
	if err != nil {
		t.Fatal(err)
	}
	src := fakesource.New(capture.NetworkTestnet, "https://fake.example")
	src.Entries[key] = []capture.Record{{
		Name: "entry", Type: "LedgerEntry", XDR: entry, Ledger: 40, LedgerKey: key, LiveUntilLedger: liveUntil,
	}}
	return src, key
}

func TestCaptureLedgerEntryRecordsTheWholeEntry(t *testing.T) {
	src, key := counterEntry(t, 1234)
	withFake(t, src)
	dir := t.TempDir()

	if _, _, err := run(t, "capture", "ledger-entry", key, "--out", dir); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	path := filepath.Join(dir, "entry.golden.json")
	f, err := golden.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if f.Type != "LedgerEntry" || f.Captured.LedgerKey != key || f.Captured.LiveUntilLedger != 1234 {
		t.Errorf("fixture = %s, provenance %+v; want a LedgerEntry with its key and TTL", f.Type, f.Captured)
	}
	if problems := golden.Lint(path); len(problems) > 0 {
		t.Errorf("the fixture does not lint clean: %v", problems)
	}

}

// TestVerifyReportsTTLDrift captures an entry, extends its TTL on the
// network, and checks verify calls that drift by name.
func TestVerifyReportsTTLDrift(t *testing.T) {
	src, key := counterEntry(t, 1234)
	withFake(t, src)
	dir := t.TempDir()
	if _, _, err := run(t, "capture", "ledger-entry", key, "--out", dir); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	path := filepath.Join(dir, "entry.golden.json")

	stdout, _, err := run(t, "verify", path)
	if err != nil || !strings.Contains(stdout, " ok") {
		t.Fatalf("an unchanged entry did not verify: %v\n%s", err, stdout)
	}

	src.Entries[key][0].LiveUntilLedger = 5678
	_, stderr, err := run(t, "verify", path)
	if err == nil {
		t.Error("verify passed although the TTL changed")
	}
	if !strings.Contains(stderr, "DRIFTED ttl changed: 1234 -> 5678") {
		t.Errorf("verify output does not name the TTL change:\n%s", stderr)
	}
	if _, statErr := os.Stat(path); statErr != nil {
		t.Fatal(statErr)
	}
}
