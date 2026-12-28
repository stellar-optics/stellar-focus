package cli

import (
	"encoding/json"
	"fmt"
	"strings"

	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// parseTopicFilter reads the comma-separated --topic flag. Each segment is a
// symbol, or "*" (or nothing) for any value.
//
// Segments are built from their JSON form because the Go type of
// SegmentFilter.ScVal differs between go-stellar-sdk releases, while the JSON
// is the RPC wire format and does not.
func parseTopicFilter(topic string) (protocol.TopicFilter, error) {
	parts := strings.Split(topic, ",")
	filter := make(protocol.TopicFilter, 0, len(parts))
	for _, part := range parts {
		wire := "*"
		if name := strings.TrimSpace(part); name != "" && name != "*" {
			sym := xdr.ScSymbol(name)
			encoded, err := xdr.MarshalBase64(xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym})
			if err != nil {
				return nil, fmt.Errorf("encoding segment %q: %w", name, err)
			}
			wire = encoded
		}
		raw, err := json.Marshal(wire)
		if err != nil {
			return nil, fmt.Errorf("encoding segment %q: %w", part, err)
		}
		var segment protocol.SegmentFilter
		if err := json.Unmarshal(raw, &segment); err != nil {
			return nil, fmt.Errorf("reading segment %q: %w", part, err)
		}
		filter = append(filter, segment)
	}
	return filter, nil
}
