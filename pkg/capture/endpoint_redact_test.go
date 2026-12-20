package capture_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/internal/fakesource"
	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

func TestRedactEndpointEdgeCases(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		in        string
		wantPart  string
		notInPart []string
	}{
		{
			name:      "userinfo and query value",
			in:        "https://user:secret@host/?api_key=x",
			wantPart:  "https://host/?api_key=REDACTED",
			notInPart: []string{"user", "secret", "=x"},
		},
		{
			name:      "ipv6 and port preserved",
			in:        "https://user:secret@[2001:db8::1]:8443/v1/rpc",
			wantPart:  "https://[2001:db8::1]:8443/v1/rpc",
			notInPart: []string{"user", "secret"},
		},
		{
			name:      "fragment dropped",
			in:        "https://host/path#token=secret",
			wantPart:  "https://host/path",
			notInPart: []string{"secret", "#"},
		},
		{
			name:      "key-like path segment redacted",
			in:        "https://host/v1/sk_live_0123456789abcdef",
			wantPart:  "https://host/v1/REDACTED",
			notInPart: []string{"sk_live"},
		},
		{
			name:      "plain endpoint unchanged",
			in:        "https://soroban-testnet.stellar.org",
			wantPart:  "https://soroban-testnet.stellar.org",
			notInPart: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := capture.RedactEndpoint(tc.in)
			if !strings.Contains(got, tc.wantPart) {
				t.Errorf("RedactEndpoint(%q) = %q, want to contain %q", tc.in, got, tc.wantPart)
			}
			for _, bad := range tc.notInPart {
				if strings.Contains(got, bad) {
					t.Errorf("RedactEndpoint(%q) = %q, must not contain %q", tc.in, got, bad)
				}
			}
		})
	}
}

func TestCaptureRedactsEndpointByDefaultAndCanKeepIt(t *testing.T) {
	t.Parallel()

	const endpoint = "https://user:secret@host/?api_key=x"
	src := fakesource.New(capture.NetworkTestnet, endpoint)
	src.Transactions["abc"] = []capture.Record{{
		Name: "envelope", Type: "TransactionEnvelope", XDR: envelopeXDR(t),
		TxHash: "abc",
	}}
	records := src.Transactions["abc"]

	fixtures, err := capture.Capture(context.Background(), src, records, capturedAt)
	if err != nil {
		t.Fatalf("Capture: %v", err)
	}
	got := fixtures[0].Captured.Endpoint
	if strings.Contains(got, "secret") || strings.Contains(got, "=x") || strings.Contains(got, "user") {
		t.Errorf("captured endpoint leaked credentials: %q", got)
	}

	kept, err := capture.CaptureWithOptions(context.Background(), src, records, capturedAt,
		capture.CaptureOptions{KeepEndpoint: true})
	if err != nil {
		t.Fatalf("CaptureWithOptions: %v", err)
	}
	if kept[0].Captured.Endpoint != endpoint {
		t.Errorf("KeepEndpoint endpoint = %q, want %q", kept[0].Captured.Endpoint, endpoint)
	}
}

func TestBundleRedactsEndpoint(t *testing.T) {
	t.Parallel()

	const endpoint = "https://user:secret@host/?api_key=x"
	src := fakesource.New(capture.NetworkTestnet, endpoint)
	src.Transactions["abc"] = []capture.Record{{
		Name: "envelope", Type: "TransactionEnvelope", XDR: envelopeXDR(t),
		TxHash: "abc",
	}}

	dir := t.TempDir()
	bundle, _, err := capture.GatherBundle(context.Background(), src,
		capture.BundleRequest{Hashes: []string{"abc"}}, dir, capturedAt)
	if err != nil {
		t.Fatalf("GatherBundle: %v", err)
	}
	if strings.Contains(bundle.Endpoint, "secret") || strings.Contains(bundle.Endpoint, "=x") {
		t.Errorf("bundle endpoint leaked credentials: %q", bundle.Endpoint)
	}
}
