package capture

import (
	"context"
	"fmt"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// A ledger entry is captured as a whole LedgerEntry: the data, the ledger it
// was last modified in, and the extension that carries its sponsor. Earlier
// captures stored only the LedgerEntryData, which loses the sponsor; both
// still load and verify, and EntryDataRecords turns a capture back into the
// old form for a suite that expects it.
const (
	typeLedgerEntry     = "LedgerEntry"
	typeLedgerEntryData = "LedgerEntryData"
)

// IsLedgerEntryType reports whether typeName is one of the forms a captured
// ledger entry is stored in.
func IsLedgerEntryType(typeName string) bool {
	return typeName == typeLedgerEntry || typeName == typeLedgerEntryData
}

// ledgerEntryRecord builds the record for one entry a source returned: the
// whole LedgerEntry, reassembled from its parts, with the key it was fetched
// by and, for contract data and code, the ledger it lives until.
func ledgerEntryRecord(name, key, dataXDR, extXDR string, lastModified uint32, liveUntil *uint32) (Record, error) {
	var entry xdr.LedgerEntry
	if err := xdr.SafeUnmarshalBase64(dataXDR, &entry.Data); err != nil {
		return Record{}, fmt.Errorf("ledger key %s: entry data does not decode: %w", key, err)
	}
	if extXDR != "" {
		if err := xdr.SafeUnmarshalBase64(extXDR, &entry.Ext); err != nil {
			return Record{}, fmt.Errorf("ledger key %s: entry extension does not decode: %w", key, err)
		}
	}
	entry.LastModifiedLedgerSeq = xdr.Uint32(lastModified)
	encoded, err := xdr.MarshalBase64(entry)
	if err != nil {
		return Record{}, fmt.Errorf("ledger key %s: encoding the entry: %w", key, err)
	}
	r := Record{
		Name:        name,
		Type:        typeLedgerEntry,
		XDR:         encoded,
		Ledger:      lastModified,
		LedgerKey:   key,
		Description: "ledger entry " + key,
	}
	if liveUntil != nil {
		r.LiveUntilLedger = *liveUntil
	}
	return r, nil
}

// EntryDataRecords returns records with every LedgerEntry reduced to its
// LedgerEntryData, the form ledger entries were captured in before the whole
// entry was kept. The extension, and with it the sponsor, is dropped; the
// other records are returned as they are.
func EntryDataRecords(records []Record) ([]Record, error) {
	out := append([]Record(nil), records...)
	for i, r := range out {
		if r.Type != typeLedgerEntry {
			continue
		}
		var entry xdr.LedgerEntry
		if err := xdr.SafeUnmarshalBase64(r.XDR, &entry); err != nil {
			return nil, fmt.Errorf("reducing %q to its data: %w", r.Name, err)
		}
		data, err := xdr.MarshalBase64(entry.Data)
		if err != nil {
			return nil, fmt.Errorf("reducing %q to its data: %w", r.Name, err)
		}
		out[i].Type, out[i].XDR = typeLedgerEntryData, data
	}
	return out, nil
}

// TTLChange is a ledger entry's live-until ledger moving between the capture
// and the check: the most common way contract state drifts without its data
// changing.
type TTLChange struct {
	From, To uint32
}

func (c TTLChange) String() string {
	return fmt.Sprintf("ttl changed: %d -> %d", c.From, c.To)
}

// entryKey is the key to fetch a ledger-entry fixture again by: the one it
// was captured with, or, for a fixture from before keys were recorded, the
// key its own data implies.
func entryKey(f *golden.Fixture) (string, error) {
	if f.Captured != nil && f.Captured.LedgerKey != "" {
		return f.Captured.LedgerKey, nil
	}
	data, err := entryData(f.Type, f.XDR)
	if err != nil {
		return "", err
	}
	key, err := data.LedgerKey()
	if err != nil {
		return "", fmt.Errorf("deriving the ledger key: %w", err)
	}
	return xdr.MarshalBase64(key)
}

// entryData returns the LedgerEntryData inside a payload of either form.
func entryData(typeName, payload string) (*xdr.LedgerEntryData, error) {
	if typeName == typeLedgerEntryData {
		var data xdr.LedgerEntryData
		if err := xdr.SafeUnmarshalBase64(payload, &data); err != nil {
			return nil, fmt.Errorf("decoding the entry data: %w", err)
		}
		return &data, nil
	}
	var entry xdr.LedgerEntry
	if err := xdr.SafeUnmarshalBase64(payload, &entry); err != nil {
		return nil, fmt.Errorf("decoding the entry: %w", err)
	}
	return &entry.Data, nil
}

// verifyLedgerEntry fetches a ledger-entry fixture's entry again and compares
// it with what is stored, and its TTL with the one captured.
func verifyLedgerEntry(ctx context.Context, src Source, f *golden.Fixture, result VerifyResult) VerifyResult {
	key, err := entryKey(f)
	if err != nil {
		result.Err = err
		return result
	}
	records, err := src.LedgerEntry(ctx, key)
	if err != nil {
		result.Err = fmt.Errorf("re-fetching ledger entry %s: %w", key, err)
		return result
	}
	if len(records) == 0 {
		result.Err = fmt.Errorf("ledger key %s: %w", key, ErrNotFound)
		return result
	}
	fresh := records[0]
	// An old LedgerEntryData fixture is compared with the data of the
	// whole entry the source now returns.
	if f.Type == typeLedgerEntryData && fresh.Type == typeLedgerEntry {
		reduced, err := EntryDataRecords([]Record{fresh})
		if err != nil {
			result.Err = err
			return result
		}
		fresh = reduced[0]
	}

	if f.Captured != nil && f.Captured.LiveUntilLedger != 0 && fresh.LiveUntilLedger != 0 &&
		f.Captured.LiveUntilLedger != fresh.LiveUntilLedger {
		result.TTLChange = &TTLChange{From: f.Captured.LiveUntilLedger, To: fresh.LiveUntilLedger}
	}
	if fresh.Type == f.Type && fresh.XDR == f.XDR {
		result.Match = result.TTLChange == nil
		return result
	}
	stored, sErr := lens.DecodeAs(f.XDR, f.Type)
	got, gErr := lens.DecodeAs(fresh.XDR, fresh.Type)
	if sErr == nil && gErr == nil {
		if diff, dErr := lens.Diff(stored, got); dErr == nil {
			result.Diff = diff
		}
	}
	return result
}
