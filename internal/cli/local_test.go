package cli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestVerifySkipsLocalFixtures(t *testing.T) {
	clearFocusEnv(t)
	dir := t.TempDir()

	src, _ := sourceWithSecrets(t)
	withFake(t, src)

	provenance := golden.NewProvenance("local", "http://localhost:8000/rpc", 5, testHash, time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC))
	provenance.NetworkPassphrase = "Standalone Network ; February 2017"
	fixture, err := golden.Build(src.Transactions[testHash][0].XDR, "TransactionEnvelope", "local capture", provenance)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, "local.golden.json"), fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	stdout, _, err := run(t, "verify", dir)
	if err != nil {
		t.Fatalf("verify error = %v", err)
	}
	if !strings.Contains(stdout, "captured from an ephemeral local network") {
		t.Errorf("verify did not skip the local fixture with the documented reason:\n%s", stdout)
	}
	if !strings.Contains(stdout, "1 skipped") {
		t.Errorf("verify summary does not count the skipped local fixture:\n%s", stdout)
	}
}
