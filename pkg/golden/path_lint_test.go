package golden_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/focustest"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestPathRejectsTraversalAndWindowsNames(t *testing.T) {
	t.Parallel()

	for _, name := range []string{
		"../escape", "a/../../b", "/absolute", `a\b`, `C:/windows`,
		"CON", "nul.txt", "COM1", "a\x00b", "",
	} {
		g := golden.New(focustest.New(), golden.WithDir(t.TempDir()))
		if _, err := g.Path(name); err == nil {
			t.Errorf("Path(%q) accepted an unsafe name", name)
		}
	}
}

func TestLintFlagsCredentialLookingEndpoint(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "env.golden.json")
	content := `{"format":"focus/v1","type":"TransactionEnvelope","xdr":"AAAA",` +
		`"captured":{"network":"testnet","at":"2026-08-05T12:00:00Z",` +
		`"endpoint":"https://user:secret@host/?api_key=x"}}`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("writing fixture: %v", err)
	}
	problems := golden.Lint(path)
	found := false
	for _, p := range problems {
		if strings.Contains(p.Field, "endpoint") || strings.Contains(p.Message, "credential") {
			found = true
		}
	}
	if !found {
		t.Errorf("lint did not flag the credential-looking endpoint: %v", problems)
	}
}
