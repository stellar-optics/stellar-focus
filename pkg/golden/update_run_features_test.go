package golden_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/focustest"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestUpdateRunSelectsMatchingFixture(t *testing.T) {
	wasUpdating := golden.Update()
	wasRun := ""
	setFlags := func(update, run string) {
		t.Helper()
		if err := flagSet("focus.update", update); err != nil {
			t.Fatal(err)
		}
		if err := flagSet("focus.update.run", run); err != nil {
			t.Fatal(err)
		}
	}
	setFlags("true", "")
	defer func() {
		_ = flagSet("focus.update", boolString(wasUpdating))
		_ = flagSet("focus.update.run", wasRun)
	}()

	dir := t.TempDir()
	env := buildEnvelope(t, 100)
	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir))
	if !g.AssertAll([]golden.Case{{Name: "first", Value: env}, {Name: "second", Value: buildEnvelope(t, 200)}}) {
		t.Fatalf("initial record failed: %s", tb.Output())
	}

	setFlags("true", "^first$")
	tb = focustest.New()
	g = golden.New(tb, golden.WithDir(dir))
	if !g.AssertAll([]golden.Case{{Name: "first", Value: env}}) {
		t.Fatalf("matching rewrite failed: %s", tb.Output())
	}
	if got := g.Rewritten(); len(got) != 1 || !strings.Contains(got[0], "first") {
		t.Fatalf("Rewritten() = %v, want first fixture", got)
	}

	// A non-matching fixture still fails, and hints at the specific command.
	tb = focustest.New()
	g = golden.New(tb, golden.WithDir(dir))
	if g.AssertAll([]golden.Case{{Name: "second", Value: buildEnvelope(t, 300)}}) {
		t.Fatal("non-matching case unexpectedly succeeded")
	}
	if !strings.Contains(tb.Output(), "-focus.update -focus.update.run='^second$'") {
		t.Fatalf("failure hint missing specific update command:\n%s", tb.Output())
	}
	_ = os.Remove(filepath.Join(dir, "second.golden.json"))
}

func TestRenderedAndProtocolProvenanceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	env := buildEnvelope(t, 100)
	fixture, err := golden.Build(env, "TransactionEnvelope", "with provenance", &golden.Provenance{
		Network: "testnet", Ledger: 42, Protocol: 23, At: "2026-12-18T00:00:00Z",
	})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if fixture.Rendered == nil || fixture.Rendered.Focus == "" || fixture.Rendered.Lens == "" {
		t.Fatalf("Build did not fill rendered versions: %+v", fixture.Rendered)
	}
	path := filepath.Join(dir, "env.golden.json")
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if problems := golden.Lint(path); len(problems) != 0 {
		t.Fatalf("Lint reported problems: %v", problems)
	}
	loaded, err := golden.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if loaded.Captured == nil || loaded.Captured.Protocol != 23 {
		t.Fatalf("protocol did not round-trip: %+v", loaded.Captured)
	}
	if loaded.Rendered == nil || loaded.Rendered.Focus != fixture.Rendered.Focus {
		t.Fatalf("rendered did not round-trip: %+v", loaded.Rendered)
	}
	raw, _ := os.ReadFile(path)
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["rendered"]; !ok {
		t.Fatalf("rendered block missing from file: %s", raw)
	}
}
