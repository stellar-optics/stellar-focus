package capture

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/stellar/go-stellar-sdk/clients/rpcclient"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
)

// EventSource fetches contract events over a ledger range.
type EventSource interface {
	Events(ctx context.Context, filter protocol.EventFilter, startLedger, endLedger uint32) ([]EventRecord, error)
}

// EventRecord is one captured event with its context.
type EventRecord struct {
	Ledger   uint32
	TxHash   string
	OpIndex  uint32
	Contract string
	Topics   []string
	ValueXDR string
	Raw      protocol.EventInfo
}

// Record converts captured events into a fixture record. The event payload is
// stored as JSON because getEvents returns topic/value XDR parts, not a single
// DiagnosticEvent XDR.
func (r EventRecord) Record() Record {
	b, err := json.Marshal(r.Raw)
	if err != nil {
		b = []byte("{}")
	}
	name := fmt.Sprintf("event-%s-%d", r.TxHash, r.OpIndex)
	if r.TxHash == "" {
		name = fmt.Sprintf("event-ledger-%d-%d", r.Ledger, r.OpIndex)
	}
	return Record{
		Name:        name,
		Type:        "ContractEvent",
		XDR:         string(b),
		Ledger:      r.Ledger,
		TxHash:      r.TxHash,
		Description: fmt.Sprintf("contract event from tx %s op %d", r.TxHash, r.OpIndex),
	}
}

// Events implements EventSource on RPCSource with pagination.
func (s *RPCSource) Events(ctx context.Context, filter protocol.EventFilter, startLedger, endLedger uint32) ([]EventRecord, error) {
	req := protocol.GetEventsRequest{
		StartLedger: startLedger,
		Filters:     []protocol.EventFilter{filter},
		Pagination:  &protocol.PaginationOptions{Limit: 100},
	}
	if endLedger > 0 {
		req.EndLedger = endLedger
	}
	var out []EventRecord
	for {
		resp, err := rpcDo(ctx, s, func(c *rpcclient.Client, ctx context.Context) (protocol.GetEventsResponse, error) {
			return c.GetEvents(ctx, req)
		})
		if err != nil {
			return nil, fmt.Errorf("rpc getEvents: %w", err)
		}
		for _, ev := range resp.Events {
			out = append(out, EventRecord{
				Ledger:   uint32(ev.Ledger),
				TxHash:   ev.TransactionHash,
				OpIndex:  ev.OpIndex,
				Contract: ev.ContractID,
				Topics:   append([]string(nil), ev.TopicXDR...),
				ValueXDR: ev.ValueXDR,
				Raw:      ev,
			})
		}
		if resp.Cursor == "" || len(resp.Events) == 0 {
			break
		}
		cur, err := protocol.ParseCursor(resp.Cursor)
		if err != nil {
			return nil, fmt.Errorf("rpc getEvents: parsing cursor: %w", err)
		}
		req.Pagination.Cursor = &cur
		req.StartLedger = 0
		req.EndLedger = 0
	}
	return out, nil
}
