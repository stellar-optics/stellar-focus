package capture_test

import (
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

func TestResolveLocalEndpoints(t *testing.T) {
	t.Setenv("FOCUS_LOCAL_HOST", "")

	for _, name := range []string{capture.NetworkLocal, "standalone"} {
		rpc, err := capture.ResolveEndpoint(name, "")
		if err != nil {
			t.Fatalf("ResolveEndpoint(%q) error = %v", name, err)
		}
		if rpc != "http://localhost:8000/rpc" {
			t.Errorf("ResolveEndpoint(%q) = %q", name, rpc)
		}
		horizon, err := capture.ResolveHorizonEndpoint(name, "")
		if err != nil {
			t.Fatalf("ResolveHorizonEndpoint(%q) error = %v", name, err)
		}
		if horizon != "http://localhost:8000" {
			t.Errorf("ResolveHorizonEndpoint(%q) = %q", name, horizon)
		}
	}

	if got := capture.NormalizeNetwork("standalone"); got != capture.NetworkLocal {
		t.Errorf("NormalizeNetwork(standalone) = %q, want local", got)
	}
}

func TestLocalHostOverride(t *testing.T) {
	t.Setenv("FOCUS_LOCAL_HOST", "quickstart.internal")
	rpc, err := capture.ResolveEndpoint("local", "")
	if err != nil {
		t.Fatalf("ResolveEndpoint() error = %v", err)
	}
	if rpc != "http://quickstart.internal:8000/rpc" {
		t.Errorf("rpc = %q, want the FOCUS_LOCAL_HOST override", rpc)
	}
	horizon, err := capture.ResolveHorizonEndpoint("local", "")
	if err != nil {
		t.Fatalf("ResolveHorizonEndpoint() error = %v", err)
	}
	if horizon != "http://quickstart.internal:8000" {
		t.Errorf("horizon = %q, want the FOCUS_LOCAL_HOST override", horizon)
	}
}
