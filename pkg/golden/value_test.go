package golden_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// valueFormats are a fixture file name in every format Load reads, plain and
// compressed.
var valueFormats = []string{
	"env.golden.json",
	"env.golden.yaml",
	"env.golden.txt",
	"env.golden.toml",
	"env.min.json",
	"env.golden.json.gz",
	"env.golden.json.zst",
	"env.golden.yaml.gz",
}

func writeValueFixture(t *testing.T, path string) {
	t.Helper()
	fixture, err := golden.Build(envelope(t), "TransactionEnvelope", "value test", nil)
	if err != nil {
		t.Fatalf("golden.Build: %v", err)
	}
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("golden.Save(%s): %v", path, err)
	}
}

func TestValueLoadsEveryFormat(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, name := range valueFormats {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(dir, name)
			writeValueFixture(t, path)

			v := golden.Value(t, path)
			decoded, ok := v.(*lens.Value)
			if !ok {
				t.Fatalf("golden.Value returned %T, want *lens.Value", v)
			}
			if decoded.Type != "TransactionEnvelope" {
				t.Errorf("decoded as %s, want TransactionEnvelope", decoded.Type)
			}
			// The value is an assertion input as it stands.
			focus.AssertEnvelopeEqual(t, envelope(t), v)
		})
	}
}

func TestValueFailsNamingThePath(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()

	missing := filepath.Join(dir, "missing.golden.json")
	tb := focustest.New()
	if v := golden.Value(tb, missing); v != nil {
		t.Errorf("a missing fixture returned %v", v)
	}
	if !tb.FatalfCalled() || !strings.Contains(tb.LastFatal(), missing) {
		t.Errorf("missing fixture: fatals = %q, want one naming %s", tb.Fatals, missing)
	}

	// A fixture whose XDR is not its recorded type.
	wrong := filepath.Join(dir, "wrong.golden.json")
	fixture, err := golden.Build(envelope(t), "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	fixture.Type = "TransactionResult"
	if err := golden.Save(wrong, fixture); err != nil {
		t.Fatal(err)
	}
	tb = focustest.New()
	golden.Value(tb, wrong)
	if !tb.FatalfCalled() || !strings.Contains(tb.LastFatal(), wrong) ||
		!strings.Contains(tb.LastFatal(), "TransactionResult") {
		t.Errorf("mistyped fixture: fatals = %q", tb.Fatals)
	}
}

func TestFixturesReturnsATable(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, name := range []string{"a.golden.json", "sub/b.golden.yaml.gz", "c.golden.toml"} {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeValueFixture(t, path)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not a fixture"), 0o600); err != nil {
		t.Fatal(err)
	}

	all := golden.Fixtures(t, dir, "")
	if len(all) != 3 {
		t.Fatalf("Fixtures(all) = %d entries, want 3: %v", len(all), keys(all))
	}
	for _, name := range []string{"a", "sub/b", "c"} {
		v, ok := all[name]
		if !ok {
			t.Errorf("no entry %q in %v", name, keys(all))
			continue
		}
		focus.AssertEnvelopeEqual(t, envelope(t), v)
	}

	yamlOnly := golden.Fixtures(t, dir, "*.yaml*")
	if len(yamlOnly) != 1 || yamlOnly["sub/b"] == nil {
		t.Errorf("Fixtures(*.yaml*) = %v", keys(yamlOnly))
	}

	tb := focustest.New()
	golden.Fixtures(tb, dir, "*.nothing")
	if !tb.FatalfCalled() || !strings.Contains(tb.LastFatal(), "no fixture") {
		t.Errorf("an empty table did not fail: %q", tb.Fatals)
	}
	tb = focustest.New()
	golden.Fixtures(tb, dir, "[")
	if !tb.FatalfCalled() {
		t.Error("a malformed pattern did not fail")
	}
}

func keys(m map[string]focus.Value) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
