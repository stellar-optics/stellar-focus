package capture

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// TestRPCSourceLedgerEntryKeepsTheWholeEntry checks the parts of a
// getLedgerEntries answer that used to be dropped: the extension carrying the
// sponsor and the entry's TTL.
func TestRPCSourceLedgerEntryKeepsTheWholeEntry(t *testing.T) {
	t.Parallel()

	data, ext := horizonTrustline(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Method != "getLedgerEntries" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"jsonrpc": "2.0",
			"id":      req.ID,
			"result": map[string]any{
				"latestLedger": 100,
				"entries": []map[string]any{{
					"key": "the-key", "xdr": data, "extXdr": ext,
					"lastModifiedLedgerSeq": 42, "liveUntilLedgerSeq": 9000,
				}},
			},
		})
	}))
	defer srv.Close()

	src := NewRPCSource(NetworkTestnet, srv.URL, time.Second)
	got, err := src.LedgerEntry(context.Background(), "requested-key")
	if err != nil {
		t.Fatalf("LedgerEntry() error = %v", err)
	}
	if len(got) != 1 || got[0].Type != "LedgerEntry" || got[0].LiveUntilLedger != 9000 ||
		got[0].LedgerKey != "the-key" || got[0].Ledger != 42 {
		t.Fatalf("record = %+v, want the whole entry with its key and TTL", got)
	}
	var entry xdr.LedgerEntry
	if err := xdr.SafeUnmarshalBase64(got[0].XDR, &entry); err != nil {
		t.Fatalf("the record is not a LedgerEntry: %v", err)
	}
	if entry.Ext.V1 == nil || entry.Ext.V1.SponsoringId == nil {
		t.Error("the sponsoring extension was dropped")
	}
}
