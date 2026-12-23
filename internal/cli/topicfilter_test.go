package cli

import (
	"encoding/json"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// The filter is checked as the JSON sent to the RPC server, which is the same
// for every go-stellar-sdk release.
func TestParseTopicFilter(t *testing.T) {
	sym := xdr.ScSymbol("transfer")
	transfer, err := xdr.MarshalBase64(xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		topic string
		want  []string
	}{
		{"transfer", []string{transfer}},
		{"transfer,*", []string{transfer, "*"}},
		{" * , transfer ,", []string{"*", transfer, "*"}},
	} {
		t.Run(tc.topic, func(t *testing.T) {
			filter, err := parseTopicFilter(tc.topic)
			if err != nil {
				t.Fatal(err)
			}
			got, err := json.Marshal(filter)
			if err != nil {
				t.Fatal(err)
			}
			want, err := json.Marshal(tc.want)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != string(want) {
				t.Errorf("parseTopicFilter(%q) = %s, want %s", tc.topic, got, want)
			}
		})
	}
}
