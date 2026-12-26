package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	return b
}

// TestVerifyUpdateRewritesDriftedFixtures is the end-to-end case: a fixture
// drifts, --update re-captures it, and the next plain verify passes.
func TestVerifyUpdateRewritesDriftedFixtures(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)
	dir := t.TempDir()
	captureIntoDir(t, dir)

	envelopePath := filepath.Join(dir, "envelope.golden.json")
	resultPath := filepath.Join(dir, "result.golden.json")
	resultBefore := readFile(t, resultPath)

	src.Transactions[testHash] = driftedRecords(t)

	stdout, stderr, err := run(t, "verify", dir, "--update")
	if err != nil {
		t.Fatalf("verify --update: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "updated from "+testHash) {
		t.Errorf("no update line:\n%s", stdout)
	}
	if !strings.Contains(stdout, "  - ") || !strings.Contains(stdout, "  + ") {
		t.Errorf("no diff printed:\n%s", stdout)
	}
	if !strings.Contains(stdout, "1 updated") {
		t.Errorf("summary does not count the update:\n%s", stdout)
	}

	f, err := golden.Load(envelopePath)
	if err != nil {
		t.Fatal(err)
	}
	if f.XDR != fixtureXDR(t, "tx_success.env.txt") {
		t.Error("the drifted fixture was not rewritten with the re-capture")
	}
	if f.Captured == nil || f.Captured.TxHash != testHash || f.Captured.Network == "" {
		t.Errorf("provenance was not kept: %+v", f.Captured)
	}
	if string(readFile(t, resultPath)) != string(resultBefore) {
		t.Error("a matching fixture was rewritten")
	}

	if _, _, err := run(t, "verify", dir); err != nil {
		t.Errorf("verify after --update still fails: %v", err)
	}
}

// TestVerifyUpdateDryRunChangesNothing checks a dry run lists what it would
// rewrite, writes nothing, and still exits with the drift code.
func TestVerifyUpdateDryRunChangesNothing(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)
	dir := t.TempDir()
	captureIntoDir(t, dir)
	envelopePath := filepath.Join(dir, "envelope.golden.json")
	before := readFile(t, envelopePath)

	src.Transactions[testHash] = driftedRecords(t)

	stdout, _, err := run(t, "verify", dir, "--update", "--dry-run")
	if code, _ := ExitCode(err); code != ExitDrift {
		t.Errorf("dry run exit code = %d (%v), want %d", code, err, ExitDrift)
	}
	if !strings.Contains(stdout, "would update from "+testHash) ||
		!strings.Contains(stdout, "1 would be updated") {
		t.Errorf("dry run did not list the fixture:\n%s", stdout)
	}
	if !strings.Contains(stdout, "  - ") || !strings.Contains(stdout, "  + ") {
		t.Errorf("dry run printed no diff:\n%s", stdout)
	}
	if string(readFile(t, envelopePath)) != string(before) {
		t.Error("dry run rewrote the fixture")
	}
}

func TestVerifyDryRunNeedsUpdate(t *testing.T) {
	withFake(t, sourceWithTx(t))
	_, _, err := run(t, "verify", t.TempDir(), "--dry-run")
	if !IsUsage(err) {
		t.Errorf("--dry-run without --update: err = %v, want a usage error", err)
	}
}

// TestVerifyUpdateKeepsAnonymizedFixturesAnonymized checks a re-capture of
// an anonymized fixture is masked the same way, never revealing the real
// addresses.
func TestVerifyUpdateKeepsAnonymizedFixturesAnonymized(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)
	dir := t.TempDir()
	if _, _, err := run(t, "capture", "tx", testHash, "--out", dir, "--mask-addresses"); err != nil {
		t.Fatal(err)
	}
	envelopePath := filepath.Join(dir, "envelope.golden.json")

	// Unchanged chain: the masked fixture matches its masked re-capture.
	if stdout, stderr, err := run(t, "verify", dir, "--update"); err != nil {
		t.Fatalf("an unchanged anonymized fixture: %v\n%s%s", err, stdout, stderr)
	}

	src.Transactions[testHash] = driftedRecords(t)
	stdout, stderr, err := run(t, "verify", dir, "--update")
	if err != nil {
		t.Fatalf("verify --update: %v\nstdout: %s\nstderr: %s", err, stdout, stderr)
	}
	f, err := golden.Load(envelopePath)
	if err != nil {
		t.Fatal(err)
	}
	if f.Captured == nil || !f.Captured.Anonymized {
		t.Fatalf("provenance lost the anonymization: %+v", f.Captured)
	}
	real := fixtureXDR(t, "tx_success.env.txt")
	if f.XDR == real {
		t.Fatal("the re-capture of an anonymized fixture was written unmasked")
	}
	if f.XDR == fixtureXDR(t, "tx_failed.env.txt") {
		t.Fatal("the anonymized fixture was not rewritten")
	}
	// Re-running finds nothing to change: the rewrite is the masked capture.
	if stdout, _, err := run(t, "verify", dir, "--update"); err != nil || strings.Contains(stdout, "updated from") {
		t.Errorf("second --update: err = %v\n%s", err, stdout)
	}
}

// TestVerifyUpdateKeepsFormatCompressionAndDescription checks a rewrite
// keeps what the file was, apart from its payload.
func TestVerifyUpdateKeepsFormatCompressionAndDescription(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)
	dir := t.TempDir()
	captureIntoDir(t, dir)

	original, err := golden.Load(filepath.Join(dir, "envelope.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	original.Description = "the failed swap"
	paths := []string{
		filepath.Join(dir, "yaml", "envelope.golden.yaml"),
		filepath.Join(dir, "gz", "envelope.golden.json.gz"),
	}
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := golden.Save(p, original); err != nil {
			t.Fatal(err)
		}
	}

	src.Transactions[testHash] = driftedRecords(t)
	if stdout, stderr, err := run(t, "verify", filepath.Join(dir, "yaml"), filepath.Join(dir, "gz"), "--update"); err != nil {
		t.Fatalf("verify --update: %v\n%s%s", err, stdout, stderr)
	}
	for _, p := range paths {
		f, err := golden.Load(p)
		if err != nil {
			t.Fatalf("%s no longer loads: %v", p, err)
		}
		if f.XDR != fixtureXDR(t, "tx_success.env.txt") {
			t.Errorf("%s was not rewritten", p)
		}
		if f.Description != "the failed swap" {
			t.Errorf("%s lost its description: %q", p, f.Description)
		}
	}
	if !golden.IsCompressed(paths[1]) || readFile(t, paths[1])[0] != 0x1f {
		t.Error("the gzipped fixture is no longer gzipped")
	}
	if strings.HasPrefix(strings.TrimSpace(string(readFile(t, paths[0]))), "{") {
		t.Error("the YAML fixture was rewritten as JSON")
	}
}

// TestVerifyUpdateRefusesWhatItCannotRecapture checks hand-written fixtures
// and fixtures bound to another network are reported, never rewritten.
func TestVerifyUpdateRefusesWhatItCannotRecapture(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)
	dir := t.TempDir()
	captureIntoDir(t, dir)

	// A fixture bound to another network.
	other := filepath.Join(dir, "envelope.golden.json")
	f, err := golden.Load(other)
	if err != nil {
		t.Fatal(err)
	}
	f.Captured.NetworkPassphrase = "Some Other Network ; 2026"
	if err := golden.Save(other, f); err != nil {
		t.Fatal(err)
	}
	otherBefore := readFile(t, other)

	// A hand-written fixture.
	hand, err := golden.Build(fixtureXDR(t, "tx_failed.env.txt"), "TransactionEnvelope", "by hand", nil)
	if err != nil {
		t.Fatal(err)
	}
	handPath := filepath.Join(dir, "hand.golden.json")
	if err := golden.Save(handPath, hand); err != nil {
		t.Fatal(err)
	}
	handBefore := readFile(t, handPath)

	src.Transactions[testHash] = driftedRecords(t)
	stdout, _, _ := run(t, "verify", dir, "--update")
	if !strings.Contains(stdout, "not updated:") ||
		!strings.Contains(stdout, "hand.golden.json: refused: no capture provenance") ||
		!strings.Contains(stdout, "envelope.golden.json: refused: network passphrase mismatch") {
		t.Errorf("refusals not reported:\n%s", stdout)
	}
	if string(readFile(t, other)) != string(otherBefore) || string(readFile(t, handPath)) != string(handBefore) {
		t.Error("a refused fixture was rewritten")
	}

	// The JSON report carries the same.
	stdout, _, _ = run(t, "verify", dir, "--update", "--format", "json")
	var report VerifyReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("decoding the report: %v\n%s", err, stdout)
	}
	refused := 0
	for _, r := range report.Results {
		if r.UpdateError != "" {
			refused++
		}
		if r.Updated {
			t.Errorf("%s reported as updated", r.Path)
		}
	}
	if refused != 2 {
		t.Errorf("report refusals = %d, want 2: %s", refused, stdout)
	}
}

// TestVerifyUpdateRespectsFilter checks --update touches only the fixtures
// the run's filters let through.
func TestVerifyUpdateRespectsFilter(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)
	dir := t.TempDir()
	captureIntoDir(t, dir)
	envelopePath := filepath.Join(dir, "envelope.golden.json")
	before := readFile(t, envelopePath)

	src.Transactions[testHash] = driftedRecords(t)
	if _, _, err := run(t, "verify", dir, "--update", "--filter", "result*"); err != nil {
		t.Fatalf("verify --update --filter: %v", err)
	}
	if string(readFile(t, envelopePath)) != string(before) {
		t.Error("--update rewrote a fixture the filter excluded")
	}
}
