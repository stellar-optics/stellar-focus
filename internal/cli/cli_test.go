package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/fakesource"
	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

const testHash = "2b2e276a8f99a2927580eca2c8d665c0adaef9526476f5549269798380a66648"

// lastSourceKind records the kind of source the command asked for, so a test
// can check that --source reached the source factory.
var lastSourceKind string

// withFake swaps the capture source and the clock so the commands run offline
// and produce byte-stable output.
func withFake(t *testing.T, src *fakesource.Source) {
	t.Helper()

	originalSource, originalNow := newSource, now
	newSource = func(kind, _, _ string, _ time.Duration) capture.Source {
		lastSourceKind = kind
		return src
	}
	now = func() time.Time { return time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { newSource, now = originalSource, originalNow })

	// The verification cache is a local artifact, so a test run keeps it in
	// a temporary directory rather than leaving one in the working tree.
	t.Setenv("FOCUS_VERIFY_CACHE", filepath.Join(t.TempDir(), "verify-cache.json"))
}

func run(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	var out, errBuf bytes.Buffer
	err = Execute(args, &out, &errBuf)
	return out.String(), errBuf.String(), err
}

func fixtureXDR(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "pkg", "fuzz", "testdata", name))
	if err != nil {
		t.Fatalf("reading %s: %v", name, err)
	}
	return strings.TrimSpace(string(b))
}

func sourceWithTx(t *testing.T) *fakesource.Source {
	t.Helper()
	src := fakesource.New(capture.NetworkTestnet, "https://fake.example")
	src.Transactions[testHash] = []capture.Record{
		{Name: "envelope", Type: "TransactionEnvelope", XDR: fixtureXDR(t, "tx_failed.env.txt"),
			Ledger: 1234, TxHash: testHash},
		{Name: "result", Type: "TransactionResult", XDR: fixtureXDR(t, "tx_failed.res.txt"),
			Ledger: 1234, TxHash: testHash},
	}
	return src
}

func TestCaptureSimulateWritesTheResponse(t *testing.T) {
	src := fakesource.New(capture.NetworkTestnet, "https://fake.example")
	src.Simulations["envelopeXDR"] = &protocol.SimulateTransactionResponse{
		LatestLedger:   777,
		MinResourceFee: 42,
	}
	withFake(t, src)
	dir := t.TempDir()

	stdout, _, err := run(t, "capture", "simulate", "envelopeXDR", "--out", dir)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	path := filepath.Join(dir, "simulation.json")
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("simulation capture was not written: %v", err)
	}
	loaded, err := capture.LoadCaptureSimulation(path)
	if err != nil {
		t.Fatalf("LoadCaptureSimulation: %v", err)
	}
	if loaded.Resp.LatestLedger != 777 || loaded.Resp.MinResourceFee != 42 {
		t.Errorf("recorded response is wrong: %+v", loaded.Resp)
	}
	if loaded.Request == nil || loaded.Request.Transaction != "envelopeXDR" {
		t.Errorf("recorded request is wrong: %+v", loaded.Request)
	}
	if !strings.Contains(stdout, "wrote") {
		t.Errorf("simulate printed nothing useful:\n%s", stdout)
	}
}

func TestCaptureSimulateSendsAuthModeAndInstructionLeeway(t *testing.T) {
	src := fakesource.New(capture.NetworkTestnet, "https://fake.example")
	src.Simulations["envelopeXDR"] = &protocol.SimulateTransactionResponse{LatestLedger: 777}
	withFake(t, src)
	dir := t.TempDir()

	_, _, err := run(t, "capture", "simulate", "envelopeXDR",
		"--out", dir, "--auth-mode", "record", "--instruction-leeway", "1000000")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	loaded, err := capture.LoadCaptureSimulation(filepath.Join(dir, "simulation.json"))
	if err != nil {
		t.Fatalf("LoadCaptureSimulation: %v", err)
	}
	if loaded.Request == nil || loaded.Request.AuthMode != "record" {
		t.Errorf("recorded request authMode is wrong: %+v", loaded.Request)
	}
	if loaded.Request.ResourceConfig == nil || loaded.Request.ResourceConfig.InstructionLeeway != 1_000_000 {
		t.Errorf("recorded request resourceConfig is wrong: %+v", loaded.Request.ResourceConfig)
	}
}

func TestCaptureSimulateRejectsInvalidAuthMode(t *testing.T) {
	src := fakesource.New(capture.NetworkTestnet, "https://fake.example")
	src.Simulations["envelopeXDR"] = &protocol.SimulateTransactionResponse{LatestLedger: 777}
	withFake(t, src)
	dir := t.TempDir()

	_, stderr, err := run(t, "capture", "simulate", "envelopeXDR", "--out", dir, "--auth-mode", "bogus")
	if err == nil {
		t.Fatal("Execute() accepted an invalid --auth-mode")
	}
	if !strings.Contains(stderr, "auth-mode") && !strings.Contains(err.Error(), "auth-mode") {
		t.Errorf("the error does not mention --auth-mode: stderr=%q err=%v", stderr, err)
	}
}

func TestCaptureWASMWritesBinaryAndMetadata(t *testing.T) {
	const contractID = "0102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f20"
	wasm := []byte{0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00}
	sum := sha256.Sum256(wasm)
	var hash xdr.Hash
	copy(hash[:], sum[:])

	entry := xdr.LedgerEntryData{
		Type: xdr.LedgerEntryTypeContractCode,
		ContractCode: &xdr.ContractCodeEntry{
			Ext:  xdr.ContractCodeEntryExt{V: 0},
			Hash: hash,
			Code: wasm,
		},
	}
	raw, err := entry.MarshalBinary()
	if err != nil {
		t.Fatalf("marshalling entry: %v", err)
	}

	key, err := capture.ContractCodeKey(contractID)
	if err != nil {
		t.Fatalf("ContractCodeKey: %v", err)
	}
	src := fakesource.New(capture.NetworkTestnet, "https://fake.example")
	src.Entries[key] = []capture.Record{{
		Name: "wasm", Type: "ContractCode", Ledger: 55,
		XDR: base64.StdEncoding.EncodeToString(raw),
	}}
	withFake(t, src)
	dir := t.TempDir()

	stdout, _, err := run(t, "capture", "wasm", contractID, "--out", dir)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	metadataPath, wasmPath := (&capture.WASMCapture{ContractID: contractID}).Paths(dir)
	for _, path := range []string{metadataPath, wasmPath} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("%s was not written: %v", path, err)
		}
	}
	saved, err := os.ReadFile(wasmPath)
	if err != nil {
		t.Fatalf("reading saved WASM: %v", err)
	}
	if string(saved) != string(wasm) {
		t.Error("saved WASM differs from the captured bytes")
	}
	if !strings.Contains(stdout, "wrote") {
		t.Errorf("wasm printed nothing useful:\n%s", stdout)
	}
}

func TestCaptureTxWritesFixtures(t *testing.T) {
	withFake(t, sourceWithTx(t))
	dir := t.TempDir()

	stdout, _, err := run(t, "capture", "tx", testHash, "--out", dir)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	for _, name := range []string{"envelope.golden.json", "result.golden.json"} {
		path := filepath.Join(dir, name)
		if _, statErr := os.Stat(path); statErr != nil {
			t.Fatalf("%s was not written: %v", path, statErr)
		}
		f, loadErr := golden.Load(path)
		if loadErr != nil {
			t.Fatalf("loading %s: %v", path, loadErr)
		}
		if f.Captured == nil || f.Captured.TxHash != testHash {
			t.Errorf("%s has no usable provenance", name)
		}
	}
	if !strings.Contains(stdout, "wrote") {
		t.Errorf("capture printed nothing useful:\n%s", stdout)
	}
}

// TestCaptureUsesTheChosenSource checks that --source reaches the source
// factory, which is the whole point of the flag.
func TestCaptureUsesTheChosenSource(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"the default", nil, "rpc"},
		{"rpc", []string{"--source", "rpc"}, "rpc"},
		{"horizon", []string{"--source", "horizon"}, "horizon"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			clearFocusEnv(t)
			withFake(t, sourceWithTx(t))
			lastSourceKind = ""

			args := append([]string{"capture", "tx", testHash, "--out", t.TempDir()}, tc.args...)
			if _, _, err := run(t, args...); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			if lastSourceKind != tc.want {
				t.Errorf("the command asked for the %q source, want %q", lastSourceKind, tc.want)
			}
		})
	}
}

func TestCaptureRespectsPrefix(t *testing.T) {
	withFake(t, sourceWithTx(t))
	dir := t.TempDir()

	if _, _, err := run(t, "capture", "tx", testHash, "--out", dir, "--prefix", "failed_swap"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "failed_swap_envelope.golden.json")); err != nil {
		t.Errorf("prefixed fixture was not written: %v", err)
	}
}

func TestCaptureMasksAddressesWhenRequested(t *testing.T) {
	withFake(t, sourceWithTx(t))
	dir := t.TempDir()
	if _, _, err := run(t, "capture", "tx", testHash, "--out", dir, "--mask-addresses"); err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	fixture, err := golden.Load(filepath.Join(dir, "envelope.golden.json"))
	if err != nil {
		t.Fatalf("loading masked fixture: %v", err)
	}
	if fixture.Captured == nil || !fixture.Captured.Anonymized {
		t.Fatal("masked fixture provenance does not record anonymization")
	}
	if fixture.XDR == fixtureXDR(t, "tx_failed.env.txt") {
		t.Fatal("--mask-addresses did not change the captured XDR")
	}
}

// TestCaptureMaskingFlags checks what --mask-addresses drops from a fixture
// by default and what --keep-provenance and --mask-signatures=false keep.
func TestCaptureMaskingFlags(t *testing.T) {
	tests := []struct {
		name         string
		flags        []string
		wantHash     bool
		wantSigsMask bool
	}{
		{name: "defaults", wantSigsMask: true},
		{name: "keep provenance", flags: []string{"--keep-provenance"}, wantHash: true, wantSigsMask: true},
		{name: "keep signatures", flags: []string{"--mask-signatures=false"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			withFake(t, sourceWithTx(t))
			dir := t.TempDir()
			args := append([]string{"capture", "tx", testHash, "--out", dir, "--mask-addresses"}, tc.flags...)
			if _, _, err := run(t, args...); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}
			path := filepath.Join(dir, "envelope.golden.json")
			raw, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(string(raw), testHash); got != tc.wantHash {
				t.Errorf("transaction hash in the fixture = %v, want %v", got, tc.wantHash)
			}
			fixture, err := golden.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if fixture.Captured.SignaturesMasked != tc.wantSigsMask {
				t.Errorf("signaturesMasked = %v, want %v", fixture.Captured.SignaturesMasked, tc.wantSigsMask)
			}
			if problems := golden.Lint(path); len(problems) > 0 {
				t.Errorf("the anonymized fixture does not lint clean: %v", problems)
			}

			// verify skips it and says why, rather than reporting an error.
			stdout, _, _ := run(t, "verify", path)
			if !strings.Contains(stdout, "SKIP") || !strings.Contains(stdout, "fixture was anonymized") {
				t.Errorf("verify output does not explain the skip:\n%s", stdout)
			}
		})
	}
}

// TestCaptureRefusesToClobber protects a hand-curated fixture from being
// silently replaced.
func TestCaptureRefusesToClobber(t *testing.T) {
	withFake(t, sourceWithTx(t))
	dir := t.TempDir()

	if _, _, err := run(t, "capture", "tx", testHash, "--out", dir); err != nil {
		t.Fatalf("first capture failed: %v", err)
	}

	_, _, err := run(t, "capture", "tx", testHash, "--out", dir)
	if err == nil {
		t.Fatal("second capture overwrote the fixture without --force")
	}
	if !strings.Contains(err.Error(), "--force") {
		t.Errorf("error does not mention how to proceed: %v", err)
	}

	if _, _, err := run(t, "capture", "tx", testHash, "--out", dir, "--force"); err != nil {
		t.Errorf("--force did not permit the overwrite: %v", err)
	}
}

func TestCaptureReportsAMissingTransaction(t *testing.T) {
	withFake(t, fakesource.New(capture.NetworkTestnet, "https://fake.example"))

	_, _, err := run(t, "capture", "tx", "nope", "--out", t.TempDir())
	if err == nil {
		t.Fatal("Execute() error = nil for a transaction that does not exist")
	}
	if !strings.Contains(err.Error(), "not found") {
		t.Errorf("error does not say the transaction was not found: %v", err)
	}
}

func TestVerifyReportsMatchingFixtures(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)
	dir := t.TempDir()

	if _, _, err := run(t, "capture", "tx", testHash, "--out", dir); err != nil {
		t.Fatalf("capture failed: %v", err)
	}

	stdout, _, err := run(t, "verify", dir)
	if err != nil {
		t.Fatalf("verify reported drift for unchanged fixtures: %v", err)
	}
	if !strings.Contains(stdout, "ok") || !strings.Contains(stdout, "2 checked") {
		t.Errorf("verify output is not a usable summary:\n%s", stdout)
	}
}

// TestVerifyJSONFormatEmitsAReport is the reason the format exists: a
// pipeline has to be able to read the result without parsing a terminal.
func TestVerifyJSONFormatEmitsAReport(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)
	dir := t.TempDir()

	if _, _, err := run(t, "capture", "tx", testHash, "--out", dir); err != nil {
		t.Fatalf("capture failed: %v", err)
	}

	stdout, _, err := run(t, "verify", dir, "--format", "json")
	if err != nil {
		t.Fatalf("verify --format json failed: %v", err)
	}

	var report VerifyReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}

	if report.Total != 2 || report.Matched != 2 {
		t.Errorf("report = %+v, want 2 fixtures and 2 matches", report)
	}
	if report.Drifted != 0 || report.Skipped != 0 || report.Errored != 0 {
		t.Errorf("report counts drifted=%d skipped=%d errored=%d, want none",
			report.Drifted, report.Skipped, report.Errored)
	}
	if len(report.Results) != 2 {
		t.Fatalf("report has %d results, want 2:\n%s", len(report.Results), stdout)
	}

	for _, result := range report.Results {
		if result.Status != statusMatched {
			t.Errorf("%s has status %q, want %q", result.Path, result.Status, statusMatched)
		}
		if result.Type == "" {
			t.Errorf("%s does not name the XDR type it holds", result.Path)
		}
		if !strings.HasSuffix(result.Path, ".golden.json") {
			t.Errorf("%s is not a fixture path", result.Path)
		}
	}
}

// TestVerifyJSONFormatSuppressesTheHumanReport checks that the JSON is the
// whole output: a document with a progress line mixed into it is not a
// document.
func TestVerifyJSONFormatSuppressesTheHumanReport(t *testing.T) {
	withFake(t, sourceWithTx(t))
	dir := t.TempDir()

	if _, _, err := run(t, "capture", "tx", testHash, "--out", dir); err != nil {
		t.Fatalf("capture failed: %v", err)
	}

	stdout, stderr, err := run(t, "verify", dir, "--format", "json")
	if err != nil {
		t.Fatalf("verify --format json failed: %v", err)
	}

	for _, unwanted := range []string{"checked:", "ok\n", "SKIP", "DRIFTED"} {
		if strings.Contains(stdout, unwanted) {
			t.Errorf("the JSON output contains human-readable text %q:\n%s", unwanted, stdout)
		}
	}
	if stderr != "" {
		t.Errorf("the JSON run wrote to stderr:\n%s", stderr)
	}

	var report VerifyReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
}

// TestVerifyJSONFormatNamesTheDriftedFields checks that a drifted fixture
// says what changed, so a report can quote it.
func TestVerifyJSONFormatNamesTheDriftedFields(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)
	dir := t.TempDir()

	if _, _, err := run(t, "capture", "tx", testHash, "--out", dir); err != nil {
		t.Fatalf("capture failed: %v", err)
	}

	// The chain now returns something else for the same hash.
	src.Transactions[testHash] = []capture.Record{
		{Name: "envelope", Type: "TransactionEnvelope", XDR: fixtureXDR(t, "tx_success.env.txt"),
			Ledger: 1234, TxHash: testHash},
		{Name: "result", Type: "TransactionResult", XDR: fixtureXDR(t, "tx_failed.res.txt"),
			Ledger: 1234, TxHash: testHash},
	}

	stdout, _, err := run(t, "verify", dir, "--format", "json")
	if err == nil {
		t.Fatal("verify reported success despite drift")
	}
	if code, _ := ExitCode(err); code != ExitDrift {
		t.Errorf("exit code %d, want %d", code, ExitDrift)
	}

	var report VerifyReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	if report.Drifted != 1 {
		t.Errorf("report counts %d drifted, want 1:\n%s", report.Drifted, stdout)
	}

	var drifted *VerifyItemResult
	for i := range report.Results {
		if report.Results[i].Status == statusDrifted {
			drifted = &report.Results[i]
		}
	}
	if drifted == nil {
		t.Fatalf("no drifted fixture in the report:\n%s", stdout)
	}
	if drifted.DiffCount == 0 || len(drifted.DiffPaths) != drifted.DiffCount {
		t.Errorf("drifted fixture reports %d differences and %d paths, want the same non-zero count:\n%s",
			drifted.DiffCount, len(drifted.DiffPaths), stdout)
	}
	if drifted.Type != "TransactionEnvelope" {
		t.Errorf("drifted fixture has type %q, want TransactionEnvelope", drifted.Type)
	}
}

// TestVerifyJSONFormatKeepsTheExitCodes checks that the format changes what
// is printed and nothing else: a CI job's pass and fail must not depend on
// how the result is rendered.
func TestVerifyJSONFormatKeepsTheExitCodes(t *testing.T) {
	t.Run("drift", func(t *testing.T) {
		src := sourceWithTx(t)
		withFake(t, src)
		dir := t.TempDir()

		if _, _, err := run(t, "capture", "tx", testHash, "--out", dir); err != nil {
			t.Fatalf("capture failed: %v", err)
		}
		src.Transactions[testHash] = driftedRecords(t)

		_, _, err := run(t, "verify", dir, "--format", "json")
		if err == nil {
			t.Fatal("verify reported success despite drift")
		}
		if code, _ := ExitCode(err); code != ExitDrift {
			t.Errorf("exit code %d, want %d", code, ExitDrift)
		}
	})

	t.Run("uncheckable", func(t *testing.T) {
		src := sourceWithTx(t)
		withFake(t, src)
		dir := t.TempDir()

		if _, _, err := run(t, "capture", "tx", testHash, "--out", dir); err != nil {
			t.Fatalf("capture failed: %v", err)
		}
		src.Err = errors.New("endpoint unreachable")

		_, _, err := run(t, "verify", dir, "--format", "json")
		if err == nil {
			t.Fatal("verify reported success when no fixture could be checked")
		}
		if code, _ := ExitCode(err); code != ExitFailure {
			t.Errorf("exit code %d, want %d", code, ExitFailure)
		}
	})
}

// TestVerifyJSONFormatReportsAFailedRun checks that a run that could not
// check anything still produces a document: a pipeline that reads the
// output should not have to handle an empty file.
func TestVerifyJSONFormatReportsAFailedRun(t *testing.T) {
	withFake(t, sourceWithTx(t))

	stdout, _, err := run(t, "verify", t.TempDir(), "--format", "json")
	if err == nil {
		t.Fatal("verify succeeded with no fixtures to check")
	}

	var report VerifyReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("output is not JSON: %v\n%s", err, stdout)
	}
	if report.Error == "" {
		t.Errorf("the report does not say what went wrong:\n%s", stdout)
	}
}

// TestVerifyRejectsAnUnknownFormat checks that a typo is refused before any
// work is done, and that it says what the choices are.
func TestVerifyRejectsAnUnknownFormat(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)

	_, _, err := run(t, "verify", t.TempDir(), "--format", "yaml")
	if err == nil {
		t.Fatal("an unknown format was accepted")
	}
	if !IsUsage(err) {
		t.Errorf("error %v is not a usage error", err)
	}
	if !strings.Contains(err.Error(), "text") || !strings.Contains(err.Error(), "json") {
		t.Errorf("error does not name the formats there are: %v", err)
	}
	if src.Calls != 0 {
		t.Errorf("the network was contacted %d time(s) for an invalid format", src.Calls)
	}
}

// TestVerifyDetectsDrift is the reason the command exists.
func TestVerifyDetectsDrift(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)
	dir := t.TempDir()

	if _, _, err := run(t, "capture", "tx", testHash, "--out", dir); err != nil {
		t.Fatalf("capture failed: %v", err)
	}

	// The chain now returns something else for the same hash.
	src.Transactions[testHash] = []capture.Record{
		{Name: "envelope", Type: "TransactionEnvelope", XDR: fixtureXDR(t, "tx_success.env.txt"),
			Ledger: 1234, TxHash: testHash},
		{Name: "result", Type: "TransactionResult", XDR: fixtureXDR(t, "tx_failed.res.txt"),
			Ledger: 1234, TxHash: testHash},
	}

	_, stderr, err := run(t, "verify", dir)
	if err == nil {
		t.Fatal("verify succeeded despite drift")
	}
	if code, _ := ExitCode(err); code == 0 {
		t.Error("verify exited 0 despite drift")
	}
	if !strings.Contains(stderr, "DRIFTED") {
		t.Errorf("verify did not flag the drifted fixture:\n%s", stderr)
	}
	// The drift must be explained, not merely announced.
	if !strings.Contains(stderr, "~") && !strings.Contains(stderr, "SeqNum") {
		t.Errorf("verify did not show what changed:\n%s", stderr)
	}
}

// TestVerifySkipsHandWrittenFixtures checks that an unverifiable fixture is
// reported as skipped rather than quietly passing.
func TestVerifySkipsHandWrittenFixtures(t *testing.T) {
	src := fakesource.New(capture.NetworkTestnet, "https://fake.example")
	withFake(t, src)

	dir := t.TempDir()
	f, err := golden.Build(fixtureXDR(t, "tx_failed.env.txt"), "TransactionEnvelope", "hand written", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, "hand.golden.json"), f); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	stdout, _, err := run(t, "verify", dir)
	if err != nil {
		t.Fatalf("verify failed on a hand-written fixture: %v", err)
	}
	if !strings.Contains(stdout, "SKIP") {
		t.Errorf("hand-written fixture was not reported as skipped:\n%s", stdout)
	}
	if src.Calls != 0 {
		t.Errorf("the network was contacted %d time(s) for an unverifiable fixture", src.Calls)
	}
}

func TestVerifyReportsAnEmptyDirectory(t *testing.T) {
	withFake(t, fakesource.New(capture.NetworkTestnet, "https://fake.example"))

	_, _, err := run(t, "verify", t.TempDir())
	if err == nil {
		t.Fatal("verify succeeded with no fixtures to check")
	}
	if !strings.Contains(err.Error(), "no fixture files") {
		t.Errorf("error is not specific: %v", err)
	}
}

func TestUnknownNetworkIsRejectedBeforeAnyRequest(t *testing.T) {
	src := fakesource.New(capture.NetworkTestnet, "https://fake.example")
	withFake(t, src)

	_, _, err := run(t, "capture", "tx", testHash, "--network", "wonderland", "--out", t.TempDir())
	if err == nil {
		t.Fatal("an unknown network was accepted")
	}
	if src.Calls != 0 {
		t.Error("a request was made despite the unknown network")
	}
}

// TestRefreshRewritesOnlyTheDecodedSection is the promise the command makes:
// the XDR is the source of truth, so a refresh may not touch it.
func TestRefreshRewritesOnlyTheDecodedSection(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "envelope.golden.json")

	fixture := staleFixture(t)
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	stdout, _, err := run(t, "refresh", dir)
	if err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	if !strings.Contains(stdout, "updated") {
		t.Errorf("refresh did not report the update:\n%s", stdout)
	}

	refreshed, err := golden.Load(path)
	if err != nil {
		t.Fatalf("loading the refreshed fixture: %v", err)
	}
	if refreshed.XDR != fixture.XDR {
		t.Error("the refresh changed the XDR")
	}
	if refreshed.Type != fixture.Type {
		t.Errorf("the refresh changed the type: %q", refreshed.Type)
	}
	if refreshed.Description != fixture.Description {
		t.Errorf("the refresh changed the description: %q", refreshed.Description)
	}
	if refreshed.Captured == nil || refreshed.Captured.TxHash != testHash {
		t.Error("the refresh lost the capture provenance")
	}
	if strings.Contains(string(refreshed.Decoded), "stale") {
		t.Errorf("the decoded section was not refreshed:\n%s", refreshed.Decoded)
	}
}

// TestRefreshLeavesCurrentFixturesAlone checks that a refresh is safe to run
// over a whole testdata directory: a fixture that is already current is not
// rewritten, so the pull request stays empty.
func TestRefreshLeavesCurrentFixturesAlone(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "envelope.golden.json")

	fixture, err := golden.Build(fixtureXDR(t, "tx_failed.env.txt"), "TransactionEnvelope", "current", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}

	stdout, _, err := run(t, "refresh", dir)
	if err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	if !strings.Contains(stdout, "unchanged") {
		t.Errorf("refresh did not report the fixture as unchanged:\n%s", stdout)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Error("a current fixture was rewritten")
	}
}

// TestRefreshDryRunChangesNothing checks that the dry run shows what would
// change without touching a byte.
func TestRefreshDryRunChangesNothing(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "envelope.golden.json")

	fixture := staleFixture(t)
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}

	stdout, _, err := run(t, "refresh", dir, "--dry-run")
	if err != nil {
		t.Fatalf("refresh --dry-run failed: %v", err)
	}
	if !strings.Contains(stdout, "would change") {
		t.Errorf("the dry run did not say what would change:\n%s", stdout)
	}
	if !strings.Contains(stdout, "- ") || !strings.Contains(stdout, "+ ") {
		t.Errorf("the dry run did not show the difference:\n%s", stdout)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Error("the dry run wrote to the fixture")
	}
}

// TestRefreshReportsAFixtureItCannotDecode checks that a broken fixture is
// reported rather than skipped: a refresh that quietly passes over a file it
// could not read is a refresh that leaves the file stale.
func TestRefreshReportsAFixtureItCannotDecode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "broken.golden.json")

	fixture := staleFixture(t)
	fixture.XDR = "!!! not xdr !!!"
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	stdout, stderr, err := run(t, "refresh", dir)
	if err == nil {
		t.Fatal("refresh succeeded on a fixture it could not decode")
	}
	if code, _ := ExitCode(err); code != ExitFailure {
		t.Errorf("refresh exited %d, want %d", code, ExitFailure)
	}
	if !strings.Contains(stderr, "ERROR") {
		t.Errorf("the broken fixture was not reported:\n%s%s", stdout, stderr)
	}
}

// staleFixture builds a fixture whose decoded section is out of date, as it
// is after the formatter changes.
func staleFixture(t *testing.T) *golden.Fixture {
	t.Helper()

	fixture, err := golden.Build(fixtureXDR(t, "tx_failed.env.txt"), "TransactionEnvelope", "stale",
		golden.NewProvenance(capture.NetworkTestnet, "https://fake.example", 1234, testHash,
			time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)))
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	fixture.Decoded = json.RawMessage(`{"stale": true}`)
	return fixture
}

func TestVersionCommand(t *testing.T) {
	stdout, _, err := run(t, "version")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.HasPrefix(stdout, "focus ") || !strings.Contains(stdout, "lens ") {
		t.Errorf("version = %q, want focus <version> (... lens <version>)", stdout)
	}
}

// stubBuildInfo makes buildVersion see bi, as a binary built that way would.
func stubBuildInfo(t *testing.T, bi *debug.BuildInfo) {
	t.Helper()
	original, originalVersion := readBuildInfo, Version
	readBuildInfo = func() (*debug.BuildInfo, bool) { return bi, bi != nil }
	Version = "dev"
	t.Cleanup(func() { readBuildInfo, Version = original, originalVersion })
}

func lensDep(version string) *debug.Module {
	return &debug.Module{Path: lensModule, Version: version}
}

func TestVersionFromGoInstallTag(t *testing.T) {
	// go install github.com/stellar-optics/stellar-focus/cmd/focus@v0.3.0
	stubBuildInfo(t, &debug.BuildInfo{
		GoVersion: "go1.25.4",
		Main:      debug.Module{Path: "github.com/stellar-optics/stellar-focus", Version: "v0.3.0"},
		Deps:      []*debug.Module{{Path: "github.com/spf13/cobra", Version: "v1.9.1"}, lensDep("v0.2.1")},
	})
	stdout, _, err := run(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	if want := "focus v0.3.0 (go1.25.4, lens v0.2.1)\n"; stdout != want {
		t.Errorf("version = %q, want %q", stdout, want)
	}
}

func TestVersionFromVCSWhenDevel(t *testing.T) {
	stubBuildInfo(t, &debug.BuildInfo{
		GoVersion: "go1.26.1",
		Main:      debug.Module{Path: "github.com/stellar-optics/stellar-focus", Version: "(devel)"},
		Deps:      []*debug.Module{lensDep("v0.2.0")},
		Settings: []debug.BuildSetting{
			{Key: "vcs", Value: "git"},
			{Key: "vcs.revision", Value: "0123456789abcdef0123456789abcdef01234567"},
			{Key: "vcs.modified", Value: "true"},
		},
	})
	stdout, _, err := run(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	if want := "focus dev (commit 0123456789ab, modified, go1.26.1, lens v0.2.0)\n"; stdout != want {
		t.Errorf("version = %q, want %q", stdout, want)
	}
}

func TestVersionLdflagsWinsAndReplacedLens(t *testing.T) {
	stubBuildInfo(t, &debug.BuildInfo{
		GoVersion: "go1.25.4",
		Main:      debug.Module{Path: "github.com/stellar-optics/stellar-focus", Version: "v0.0.0-20261201000000-abcdef123456"},
		Deps: []*debug.Module{{
			Path: lensModule, Version: "v0.2.1",
			Replace: &debug.Module{Path: "../stellar-xdr-lens"},
		}},
	})
	Version = "v1.0.0"
	stdout, _, err := run(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	if want := "focus v1.0.0 (go1.25.4, lens replaced by ../stellar-xdr-lens)\n"; stdout != want {
		t.Errorf("version = %q, want %q", stdout, want)
	}
}

func TestVersionWithoutBuildInfo(t *testing.T) {
	stubBuildInfo(t, nil)
	stdout, _, err := run(t, "version")
	if err != nil {
		t.Fatal(err)
	}
	if want := "focus dev (" + runtime.Version() + ", lens unknown)\n"; stdout != want {
		t.Errorf("version = %q, want %q", stdout, want)
	}
}

func TestVersionJSONHasStableKeys(t *testing.T) {
	stubBuildInfo(t, &debug.BuildInfo{
		GoVersion: "go1.25.4",
		Main:      debug.Module{Version: "v0.3.0"},
		Deps:      []*debug.Module{lensDep("v0.2.1")},
	})
	stdout, _, err := run(t, "version", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(stdout), &got); err != nil {
		t.Fatalf("version --json is not JSON: %v\n%s", err, stdout)
	}
	want := map[string]any{
		"version": "v0.3.0", "commit": "", "modified": false,
		"go": "go1.25.4", "lens": "v0.2.1",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("version --json = %v, want %v", got, want)
	}
}

func TestDoctorPrintsTheVersionLine(t *testing.T) {
	clearFocusEnv(t)
	stubBuildInfo(t, &debug.BuildInfo{
		GoVersion: "go1.25.4",
		Main:      debug.Module{Version: "v0.3.0"},
		Deps:      []*debug.Module{lensDep("v0.2.1")},
	})
	t.Chdir(t.TempDir())
	// An unknown network and a closed port keep every probe offline.
	stdout, _, _ := run(t, "doctor", "--network", "wonderland",
		"--rpc-url", "http://127.0.0.1:1", "--timeout", "1s")
	first, _, _ := strings.Cut(stdout, "\n")
	if want := "focus v0.3.0 (go1.25.4, lens v0.2.1)"; first != want {
		t.Errorf("doctor first line = %q, want %q\n%s", first, want, stdout)
	}
}

func TestVersionCommandWithCommit(t *testing.T) {
	oldVersion, oldCommit := Version, Commit
	t.Cleanup(func() { Version, Commit = oldVersion, oldCommit })
	Version, Commit = "v0.2.0", "abc1234"

	stdout, _, err := run(t, "version")
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	got := strings.TrimSpace(stdout)
	if !strings.Contains(got, "v0.2.0") || !strings.Contains(got, "abc1234") {
		t.Errorf("version = %q, want it to contain v0.2.0 and abc1234", got)
	}
}

func TestLedgerKeyAccountCommand(t *testing.T) {
	const address = "GAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAWHF"
	wantKey, err := capture.NewAccountLedgerKey(address)
	if err != nil {
		t.Fatalf("NewAccountLedgerKey() error = %v", err)
	}
	want, err := capture.EncodeLedgerKey(wantKey)
	if err != nil {
		t.Fatalf("EncodeLedgerKey() error = %v", err)
	}

	stdout, _, err := run(t, "ledger-key", "account", address)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if strings.TrimSpace(stdout) != want {
		t.Fatalf("ledger-key output = %q, want %q", strings.TrimSpace(stdout), want)
	}
}

func TestBareInvocationPrintsHelp(t *testing.T) {
	stdout, _, err := run(t)
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	for _, want := range []string{"capture", "verify", "Usage"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("help does not mention %q", want)
		}
	}
}

// TestLintAcceptsACleanFixture checks the ordinary case: a fixture nobody
// has touched is clean, and the command says so.
func TestLintAcceptsACleanFixture(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "envelope.golden.json")

	fixture, err := golden.Build(fixtureXDR(t, "tx_failed.env.txt"), "TransactionEnvelope", "clean", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	stdout, _, err := run(t, "lint", dir)
	if err != nil {
		t.Fatalf("lint reported a problem with a clean fixture: %v", err)
	}
	if !strings.Contains(stdout, "ok") {
		t.Errorf("lint did not report the fixture as clean:\n%s", stdout)
	}
}

// TestLintReportsCorruptedFixtures is the reason the command exists: a
// fixture damaged by a hand-edit or a bad merge is caught here rather than
// when a test fails weeks later.
func TestLintReportsCorruptedFixtures(t *testing.T) {
	dir := t.TempDir()

	broken := map[string]string{
		"invalid-json.golden.json": `{"format": "focus/v1", "type": "TransactionEnvelope",}`,
		"bad-base64.golden.json":   `{"format": "focus/v1", "type": "TransactionEnvelope", "xdr": "!!! not base64 !!!"}`,
		"wrong-type.golden.json":   `{"format": "focus/v1", "type": "TransactionResult", "xdr": "AAAA"}`,
		"old-format.golden.json":   `{"format": "focus/v0", "type": "TransactionEnvelope", "xdr": "AAAA"}`,
	}
	for name, content := range broken {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatalf("writing %s: %v", name, err)
		}
	}

	stdout, stderr, err := run(t, "lint", dir)
	if err == nil {
		t.Fatal("lint succeeded on corrupted fixtures")
	}
	if code, _ := ExitCode(err); code != ExitFailure {
		t.Errorf("lint exited %d, want %d", code, ExitFailure)
	}
	for _, name := range []string{"invalid-json", "bad-base64", "wrong-type", "old-format"} {
		if !strings.Contains(stderr, name) {
			t.Errorf("the broken fixture %s was not reported:\n%s%s", name, stdout, stderr)
		}
	}
	// The message must say what is wrong, not only that something is.
	if !strings.Contains(stderr, "not valid base64") {
		t.Errorf("the problems are not explained:\n%s", stderr)
	}
}

// TestLintReportsAnEmptyDirectory checks that the command says so rather
// than passing a check that never ran.
func TestLintReportsAnEmptyDirectory(t *testing.T) {
	_, _, err := run(t, "lint", t.TempDir())
	if err == nil {
		t.Fatal("lint succeeded with no fixtures to check")
	}
	if !strings.Contains(err.Error(), "no fixture files") {
		t.Errorf("error is not specific: %v", err)
	}
}

// TestLintFindsNestedFixtures checks that the same nested fixtures verify
// finds are linted too: a fixture in a subdirectory is still a fixture.
func TestLintFindsNestedFixtures(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "soroban")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("creating %s: %v", nested, err)
	}

	for _, path := range []string{
		filepath.Join(dir, "envelope.golden.json"),
		filepath.Join(nested, "result.golden.json"),
	} {
		fixture, err := golden.Build(fixtureXDR(t, "tx_failed.env.txt"), "TransactionEnvelope", "clean", nil)
		if err != nil {
			t.Fatalf("Build() error = %v", err)
		}
		if err := golden.Save(path, fixture); err != nil {
			t.Fatalf("Save() error = %v", err)
		}
	}

	stdout, stderr, err := run(t, "lint", dir)
	if err != nil {
		t.Fatalf("lint reported a problem with clean fixtures: %v\n%s", err, stderr)
	}
	if !strings.Contains(stdout, "2 checked: 2 clean") {
		t.Errorf("the nested fixture was not linted:\n%s", stdout)
	}
}

// mustWriteFixture writes an empty file, for tests that care about which
// paths a scan finds rather than what is in them.
func mustWriteFixture(t *testing.T, path string) {
	t.Helper()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("creating %s: %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatalf("writing %s: %v", path, err)
	}
}

// TestCollectFixturesFindsNestedDirectories is the case the old scan missed:
// a suite that keeps its fixtures in subdirectories must have all of them
// checked, not just the ones at the top.
func TestCollectFixturesFindsNestedDirectories(t *testing.T) {
	dir := t.TempDir()

	top := filepath.Join(dir, "envelope.golden.json")
	nested := filepath.Join(dir, "soroban", "result.golden.json")
	deeper := filepath.Join(dir, "envelopes", "payments", "v2.golden.json")
	mustWriteFixture(t, top)
	mustWriteFixture(t, nested)
	mustWriteFixture(t, deeper)
	mustWriteFixture(t, filepath.Join(dir, "notes.txt"))

	paths, err := collectFixtures([]string{dir})
	if err != nil {
		t.Fatalf("collectFixtures(dir): %v", err)
	}

	found := map[string]bool{}
	for _, path := range paths {
		found[path] = true
	}
	for _, want := range []string{top, nested, deeper} {
		if !found[want] {
			t.Errorf("%s was not collected:\n%v", want, paths)
		}
	}
	if found[filepath.Join(dir, "notes.txt")] {
		t.Errorf("a file that is not a fixture was collected:\n%v", paths)
	}
}

// TestCollectFixturesSkipsHiddenDirectories checks that version-control and
// editor directories are left alone.
func TestCollectFixturesSkipsHiddenDirectories(t *testing.T) {
	dir := t.TempDir()

	kept := filepath.Join(dir, "envelope.golden.json")
	mustWriteFixture(t, kept)
	mustWriteFixture(t, filepath.Join(dir, ".git", "hidden.golden.json"))
	mustWriteFixture(t, filepath.Join(dir, ".scratch", "hidden.golden.json"))

	paths, err := collectFixtures([]string{dir})
	if err != nil {
		t.Fatalf("collectFixtures(dir): %v", err)
	}
	if len(paths) != 1 || paths[0] != kept {
		t.Errorf("scan = %v, want only %s", paths, kept)
	}
}

// TestCollectFixturesHonoursFocusignore checks that a suite can keep
// throwaway fixtures next to the real ones without them being checked.
func TestCollectFixturesHonoursFocusignore(t *testing.T) {
	dir := t.TempDir()

	kept := filepath.Join(dir, "envelope.golden.json")
	ignored := filepath.Join(dir, "bench", "envelope.golden.json")
	mustWriteFixture(t, kept)
	mustWriteFixture(t, ignored)

	ignoreFile := filepath.Join(dir, ".focusignore")
	if err := os.WriteFile(ignoreFile,
		[]byte("# scratch fixtures\nbench\n"), 0o644); err != nil {
		t.Fatalf("writing .focusignore: %v", err)
	}

	paths, err := collectFixtures([]string{dir})
	if err != nil {
		t.Fatalf("collectFixtures(dir): %v", err)
	}
	if len(paths) != 1 || paths[0] != kept {
		t.Errorf("scan = %v, want only %s", paths, kept)
	}
}

// TestCollectFixturesHonoursFocusignoreInTheWorkingDirectory checks that the
// ignore file at the root of a project applies to a relative scan.
func TestCollectFixturesHonoursFocusignoreInTheWorkingDirectory(t *testing.T) {
	dir := t.TempDir()

	kept := filepath.Join("testdata", "envelope.golden.json")
	ignored := filepath.Join("testdata", "bench", "envelope.golden.json")
	mustWriteFixture(t, filepath.Join(dir, kept))
	mustWriteFixture(t, filepath.Join(dir, ignored))

	if err := os.WriteFile(filepath.Join(dir, ".focusignore"),
		[]byte("testdata/bench\n"), 0o644); err != nil {
		t.Fatalf("writing .focusignore: %v", err)
	}

	t.Chdir(dir)

	paths, err := collectFixtures([]string{"testdata"})
	if err != nil {
		t.Fatalf("collectFixtures(dir): %v", err)
	}
	if len(paths) != 1 || paths[0] != kept {
		t.Errorf("scan = %v, want only %s", paths, kept)
	}
}

// TestCollectFixturesHonoursWildcardIgnoreRules checks that a rule may carry
// wildcards, and that it then matches the path it names.
func TestCollectFixturesHonoursWildcardIgnoreRules(t *testing.T) {
	dir := t.TempDir()

	kept := filepath.Join(dir, "envelope.golden.json")
	ignored := filepath.Join(dir, "bench", "envelope.golden.json")
	mustWriteFixture(t, kept)
	mustWriteFixture(t, ignored)

	if err := os.WriteFile(filepath.Join(dir, ".focusignore"),
		[]byte("be*\n"), 0o644); err != nil {
		t.Fatalf("writing .focusignore: %v", err)
	}

	paths, err := collectFixtures([]string{dir})
	if err != nil {
		t.Fatalf("collectFixtures(dir): %v", err)
	}
	if len(paths) != 1 || paths[0] != kept {
		t.Errorf("scan = %v, want only %s", paths, kept)
	}
}

// TestCollectFixturesMatchesGlobPatterns checks that a pattern reaches into
// nested directories.
func TestCollectFixturesMatchesGlobPatterns(t *testing.T) {
	dir := t.TempDir()

	top := filepath.Join(dir, "envelope.golden.json")
	nested := filepath.Join(dir, "soroban", "result.golden.json")
	mustWriteFixture(t, top)
	mustWriteFixture(t, nested)

	paths, err := collectFixtures([]string{filepath.Join(dir, "**", "*.golden.json")})
	if err != nil {
		t.Fatalf("collectFixtures(pattern): %v", err)
	}
	if len(paths) != 2 {
		t.Errorf("pattern matched %v, want both fixtures", paths)
	}

	// A pattern without "**" stays in one directory.
	paths, err = collectFixtures([]string{filepath.Join(dir, "*.golden.json")})
	if err != nil {
		t.Fatalf("collectFixtures(pattern): %v", err)
	}
	if len(paths) != 1 || paths[0] != top {
		t.Errorf("pattern matched %v, want only %s", paths, top)
	}
}

// TestCollectFixturesReportsAMissingPath checks that a path that is not
// there is an error rather than a silent no-op.
func TestCollectFixturesReportsAMissingPath(t *testing.T) {
	dir := t.TempDir()

	if _, err := collectFixtures([]string{filepath.Join(dir, "nope")}); err == nil {
		t.Error("a missing path was accepted")
	}
}

// TestVerifyChecksNestedFixtures is the end of the story: a suite whose
// fixtures live in subdirectories is checked in full.
func TestVerifyChecksNestedFixtures(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)

	dir := t.TempDir()
	nested := filepath.Join(dir, "soroban")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatalf("creating %s: %v", nested, err)
	}
	captureIntoDir(t, dir)
	captureIntoDir(t, nested)

	stdout, stderr, err := run(t, "verify", dir)
	if err != nil {
		t.Fatalf("verify: %v\nstderr: %s", err, stderr)
	}
	if !strings.Contains(stdout, "4 checked: 4 ok") {
		t.Errorf("nested fixtures were not checked:\n%s", stdout)
	}
}

// TestVerifyAcceptsAPattern checks that a pattern is a valid argument.
func TestVerifyAcceptsAPattern(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)

	dir := t.TempDir()
	captureIntoDir(t, dir)

	stdout, stderr, err := run(t, "verify", filepath.Join(dir, "*.golden.json"))
	if err != nil {
		t.Fatalf("verify: %v\nstderr: %s", err, stderr)
	}
	if !strings.Contains(stdout, "2 checked: 2 ok") {
		t.Errorf("pattern did not match the fixtures:\n%s", stdout)
	}
}

// unformattedFixture writes a canonical fixture, then damages its encoding the
// way a hand-edit or a Windows checkout does, returning the canonical bytes it
// should be restored to.
func unformattedFixture(t *testing.T) (path string, canonical []byte) {
	t.Helper()

	path = filepath.Join(t.TempDir(), "envelope.golden.json")
	if err := golden.Save(path, staleFixture(t)); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	canonical, err := golden.CanonicalBytes(path)
	if err != nil {
		t.Fatalf("CanonicalBytes() error = %v", err)
	}

	// CRLF line endings plus trailing spaces: valid JSON, non-canonical
	// bytes.
	mangled := strings.ReplaceAll(string(canonical), "\n", "  \r\n")
	if err := os.WriteFile(path, []byte(mangled), 0o600); err != nil {
		t.Fatalf("writing the unformatted fixture: %v", err)
	}
	return path, canonical
}

// TestFmtCanonicalizesAFixtureInPlace is the command's contract: the file is
// rewritten with canonical whitespace and nothing else about it changes.
func TestFmtCanonicalizesAFixtureInPlace(t *testing.T) {
	path, canonical := unformattedFixture(t)

	stdout, _, err := run(t, "fmt", path)
	if err != nil {
		t.Fatalf("fmt failed: %v", err)
	}
	if !strings.Contains(stdout, "updated") {
		t.Errorf("fmt did not report the rewrite:\n%s", stdout)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the formatted fixture: %v", err)
	}
	if !bytes.Equal(after, canonical) {
		t.Errorf("formatted bytes differ from canonical form:\n--- got ---\n%s\n--- want ---\n%s", after, canonical)
	}
	if strings.ContainsAny(string(after), "\r") {
		t.Error("formatted fixture still carries CR line endings")
	}

	// The data is untouched: formatting is not a refresh.
	formatted, err := golden.Load(path)
	if err != nil {
		t.Fatalf("loading the formatted fixture: %v", err)
	}
	if formatted.XDR == "" || formatted.Type != "TransactionEnvelope" {
		t.Errorf("formatting lost fixture data: %+v", formatted)
	}
	if !strings.Contains(string(formatted.Decoded), "stale") {
		t.Errorf("formatting refreshed the decoded section:\n%s", formatted.Decoded)
	}
}

// TestFmtLeavesCanonicalFixturesAlone checks that running fmt over a clean
// directory produces no diff.
func TestFmtLeavesCanonicalFixturesAlone(t *testing.T) {
	path, canonical := unformattedFixture(t)
	if _, _, err := run(t, "fmt", path); err != nil {
		t.Fatalf("fmt failed: %v", err)
	}

	stdout, _, err := run(t, "fmt", path)
	if err != nil {
		t.Fatalf("fmt on a canonical fixture failed: %v", err)
	}
	if !strings.Contains(stdout, "unchanged") {
		t.Errorf("canonical fixture was not reported unchanged:\n%s", stdout)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}
	if !bytes.Equal(after, canonical) {
		t.Error("a canonical fixture was rewritten")
	}
}

// TestFmtCheckFailsOnAnUnformattedFixture is the CI contract: --check exits
// with status 1 and writes nothing.
func TestFmtCheckFailsOnAnUnformattedFixture(t *testing.T) {
	path, _ := unformattedFixture(t)
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}

	stdout, _, err := run(t, "fmt", "--check", path)
	if err == nil {
		t.Fatal("fmt --check passed for an unformatted fixture")
	}
	if code, _ := ExitCode(err); code != ExitFailure {
		t.Errorf("exit code = %d, want %d", code, ExitFailure)
	}
	if !strings.Contains(stdout, "would change") {
		t.Errorf("--check did not name the fixture as unformatted:\n%s", stdout)
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}
	if !bytes.Equal(before, after) {
		t.Error("--check wrote to the fixture")
	}
}

// TestFmtCheckAcceptsCanonicalFixtures checks the other half of --check: a
// formatted tree exits zero so CI can trust it.
func TestFmtCheckAcceptsCanonicalFixtures(t *testing.T) {
	path, _ := unformattedFixture(t)
	if _, _, err := run(t, "fmt", path); err != nil {
		t.Fatalf("fmt failed: %v", err)
	}

	stdout, _, err := run(t, "fmt", "--check", path)
	if err != nil {
		t.Fatalf("fmt --check failed for a canonical fixture: %v", err)
	}
	if !strings.Contains(stdout, "unchanged") {
		t.Errorf("--check did not report the fixture as canonical:\n%s", stdout)
	}
}

// TestFmtSortsYAMLKeys checks that canonicalization applies the format's key
// order rather than preserving a hand-edit's.
func TestFmtSortsYAMLKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "envelope.golden.yaml")
	if err := golden.SaveAs(path, staleFixture(t), golden.YAML); err != nil {
		t.Fatalf("SaveAs() error = %v", err)
	}
	canonical, err := golden.CanonicalBytes(path)
	if err != nil {
		t.Fatalf("CanonicalBytes() error = %v", err)
	}

	// Move the xdr line above the format line: the reader accepts any key
	// order, the writer emits one.
	lines := strings.Split(string(canonical), "\n")
	var reordered []string
	var xdrLine string
	for _, line := range lines {
		if strings.HasPrefix(line, "xdr: ") {
			xdrLine = line
			continue
		}
		reordered = append(reordered, line)
	}
	if xdrLine == "" {
		t.Fatal("fixture has no xdr line")
	}
	mangled := xdrLine + "\n" + strings.Join(reordered, "\n")
	if err := os.WriteFile(path, []byte(mangled), 0o600); err != nil {
		t.Fatalf("writing the reordered fixture: %v", err)
	}

	if _, _, err := run(t, "fmt", path); err != nil {
		t.Fatalf("fmt failed: %v", err)
	}
	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading the fixture: %v", err)
	}
	if !bytes.Equal(after, canonical) {
		t.Errorf("YAML keys were not restored to canonical order:\n--- got ---\n%s\n--- want ---\n%s", after, canonical)
	}
}

// TestFmtReportsABrokenFixture checks that a fixture fmt cannot parse is an
// error with a non-zero exit, not a silent skip.
func TestFmtReportsABrokenFixture(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "broken.golden.json")
	if err := os.WriteFile(path, []byte(`{"format": "focus/v1",`), 0o600); err != nil {
		t.Fatalf("writing the broken fixture: %v", err)
	}

	_, stderr, err := run(t, "fmt", dir)
	if err == nil {
		t.Fatal("fmt succeeded for an unparseable fixture")
	}
	if code, _ := ExitCode(err); code != ExitFailure {
		t.Errorf("exit code = %d, want %d", code, ExitFailure)
	}
	if !strings.Contains(stderr, "ERROR") {
		t.Errorf("the broken fixture was not reported:\n%s", stderr)
	}
}

// TestCaptureWarnsWhenTheSourceReturnsNoMeta checks that a capture without
// transaction meta says so on stderr, since every meta assertion would have
// nothing to run on.
func TestCaptureWarnsWhenTheSourceReturnsNoMeta(t *testing.T) {
	withFake(t, sourceWithTx(t))

	_, stderr, err := run(t, "capture", "tx", testHash, "--out", t.TempDir())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if !strings.Contains(stderr, "warning: tx 2b2e276a") ||
		!strings.Contains(stderr, "fake returned no transaction meta, so no meta fixture was written") {
		t.Errorf("no missing-meta warning on stderr:\n%s", stderr)
	}
}

func TestCaptureBatchWarnsWhenTheSourceReturnsNoMeta(t *testing.T) {
	withFake(t, sourceWithBatch(t))
	batch := writeBatchFile(t, strings.Join(batchHashes, "\n")+"\n")

	_, stderr, err := run(t, "capture", "tx", "--batch", batch, "--out", t.TempDir())
	if err != nil {
		t.Fatalf("capture --batch: %v", err)
	}
	if !strings.Contains(stderr, "[1/2] warning: tx 2b2e276a: fake returned no transaction meta") {
		t.Errorf("no missing-meta warning for the batch entry:\n%s", stderr)
	}
}

func TestMissingMetaWarning(t *testing.T) {
	horizon := capture.NewHorizonSource(capture.NetworkTestnet, "https://horizon.example", 0)
	envelope := capture.Record{Type: "TransactionEnvelope"}
	meta := capture.Record{Type: "TransactionMeta"}

	if got := missingMetaWarning(horizon, testHash, []capture.Record{envelope, meta}); got != "" {
		t.Errorf("warning with meta present: %q", got)
	}
	got := missingMetaWarning(horizon, testHash, []capture.Record{envelope})
	if !strings.Contains(got, "horizon returned no transaction meta") || !strings.Contains(got, "--meta-rpc-url") {
		t.Errorf("Horizon warning does not point at --meta-rpc-url: %q", got)
	}
}

func TestMetaRPCURLNeedsTheHorizonSource(t *testing.T) {
	clearFocusEnv(t)
	withFake(t, sourceWithTx(t))

	_, _, err := run(t, "capture", "tx", testHash, "--out", t.TempDir(), "--meta-rpc-url", "https://rpc.example")
	if err == nil || !strings.Contains(err.Error(), "--meta-rpc-url needs --source horizon") {
		t.Fatalf("Execute() error = %v, want a usage error naming --source horizon", err)
	}
}
