package cli

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stellar-optics/stellar-focus/internal/fakesource"
	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

const secondHash = "0f9e8d7c6b5a49382716051f2e3d4c5b6a79887766554433221100ffeeddccbb"

// twoTxSource serves two transactions, so a bundle has more than one.
func twoTxSource(t *testing.T) *fakesource.Source {
	t.Helper()
	src := sourceWithTx(t)
	src.Transactions[secondHash] = []capture.Record{
		{Name: "envelope", Type: "TransactionEnvelope", XDR: fixtureXDR(t, "tx_soroban.env.txt"),
			Ledger: 1240, TxHash: secondHash},
		{Name: "result", Type: "TransactionResult", XDR: fixtureXDR(t, "tx_soroban.res.txt"),
			Ledger: 1240, TxHash: secondHash},
	}
	return src
}

func TestBundleCaptureAndVerify(t *testing.T) {
	withFake(t, twoTxSource(t))
	t.Chdir(t.TempDir())
	out := "flow"

	stdout, stderr, err := run(t, "bundle", "capture", "account-flow", testHash, secondHash,
		"--out", out, "--description", "setup then swap")
	if err != nil {
		t.Fatalf("bundle capture: %v\n%s%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "bundle account-flow: 2 transaction(s), 4 member(s)") {
		t.Errorf("unexpected capture output:\n%s", stdout)
	}
	manifest := filepath.Join(out, "account-flow.bundle.json")
	bundle, err := capture.LoadBundle(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.Description != "setup then swap" || bundle.Members[2].TxHash != secondHash {
		t.Errorf("manifest = %+v", bundle)
	}
	if _, err := os.Stat(filepath.Join(out, "account-flow_tx02_envelope.golden.json")); err != nil {
		t.Error(err)
	}
	if entries, _ := os.ReadDir(".focus"); len(entries) != 0 {
		t.Errorf("the checkpoint outlived a successful capture: %v", entries)
	}

	stdout, stderr, err = run(t, "bundle", "verify", manifest)
	if err != nil {
		t.Fatalf("bundle verify: %v\n%s%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "4 checked: 4 ok") {
		t.Errorf("bundle verify:\n%s", stdout)
	}

	// A directory finds the manifest too.
	if _, _, err := run(t, "bundle", "verify", out); err != nil {
		t.Errorf("bundle verify <dir>: %v", err)
	}
}

func TestBundleCaptureIsAllOrNothing(t *testing.T) {
	withFake(t, sourceWithTx(t))
	t.Chdir(t.TempDir())

	_, _, err := run(t, "bundle", "capture", "flow", testHash, secondHash, "--out", "out")
	if err == nil || exitOf(err) != ExitFailure {
		t.Fatalf("a missing transaction: err = %v", err)
	}
	if !strings.Contains(err.Error(), "--resume") {
		t.Errorf("the failure does not mention --resume: %v", err)
	}
	if entries, _ := os.ReadDir("out"); len(entries) != 0 {
		t.Errorf("a failed capture wrote files: %v", entries)
	}
}

// TestBundleCaptureResumes checks a resumed capture reads what the first
// run fetched from its checkpoint rather than fetching it again.
func TestBundleCaptureResumes(t *testing.T) {
	src := sourceWithTx(t)
	full := twoTxSource(t)
	withFake(t, src)
	t.Chdir(t.TempDir())

	if _, _, err := run(t, "bundle", "capture", "flow", testHash, secondHash, "--out", "out"); err == nil {
		t.Fatal("the first run should fail on the missing transaction")
	}

	// The second transaction becomes available; the first is gone from the
	// source but was checkpointed.
	src.Transactions[secondHash] = full.Transactions[secondHash]
	delete(src.Transactions, testHash)

	stdout, stderr, err := run(t, "bundle", "capture", "flow", testHash, secondHash, "--out", "out", "--resume")
	if err != nil {
		t.Fatalf("resume: %v\n%s%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "resuming: 1 of 2 transaction(s) already fetched") {
		t.Errorf("resume did not say what it skipped:\n%s", stdout)
	}
	if _, err := os.Stat(filepath.Join("out", "flow_tx01_envelope.golden.json")); err != nil {
		t.Error("the checkpointed transaction was not written")
	}

	// Without --resume an old checkpoint is never used.
	if _, _, err := run(t, "bundle", "capture", "again", testHash, "--out", "out2"); err == nil {
		t.Error("a fresh capture used a stale checkpoint")
	}
}

func TestBundleCaptureFromFile(t *testing.T) {
	withFake(t, twoTxSource(t))
	t.Chdir(t.TempDir())
	if err := os.WriteFile("hashes.txt", []byte("# the flow\n"+testHash+"\n\n"+secondHash+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	stdout, stderr, err := run(t, "bundle", "capture", "flow", "--from-file", "hashes.txt", "--out", "out")
	if err != nil {
		t.Fatalf("--from-file: %v\n%s%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "2 transaction(s)") {
		t.Errorf("--from-file:\n%s", stdout)
	}

	if _, _, err := run(t, "bundle", "capture", "flow"); !IsUsage(err) {
		t.Errorf("no hashes: err = %v, want a usage error", err)
	}
}

func TestBundleVerifyReportsDriftAndMissingMembers(t *testing.T) {
	src := twoTxSource(t)
	drifted, original := driftedRecords(t), src.Transactions[testHash]
	withFake(t, src)
	t.Chdir(t.TempDir())
	if _, _, err := run(t, "bundle", "capture", "flow", testHash, secondHash, "--out", "out"); err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join("out", "flow.bundle.json")

	src.Transactions[testHash] = drifted
	_, stderr, err := run(t, "bundle", "verify", manifest)
	if exitOf(err) != ExitDrift || !strings.Contains(stderr, "DRIFTED") {
		t.Errorf("drift: exit %d, err %v\n%s", exitOf(err), err, stderr)
	}

	// Shared output formats.
	stdout, _, _ := run(t, "bundle", "verify", manifest, "--format", "json")
	var report VerifyReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil || report.Drifted != 1 || report.Total != 4 {
		t.Errorf("json report: %v %+v", err, report)
	}
	stdout, _, _ = run(t, "bundle", "verify", manifest, "--format", "tap")
	if !strings.HasPrefix(stdout, "TAP version") {
		t.Errorf("tap report:\n%s", stdout)
	}
	stdout, _, _ = run(t, "bundle", "verify", manifest, "--format", "junit")
	if !strings.Contains(stdout, "<testsuite") {
		t.Errorf("junit report:\n%s", stdout)
	}

	// A missing member is a failure, in bundle verify and in plain verify.
	src.Transactions[testHash] = original
	if err := os.Remove(filepath.Join("out", "flow_tx02_result.golden.json")); err != nil {
		t.Fatal(err)
	}
	_, stderr, err = run(t, "bundle", "verify", manifest)
	if exitOf(err) != ExitFailure || !strings.Contains(stderr, "missing or unreadable bundle member") {
		t.Errorf("missing member: exit %d\n%s", exitOf(err), stderr)
	}
	_, stderr, err = run(t, "verify", "out")
	if exitOf(err) != ExitFailure || !strings.Contains(stderr, "lists this member, but it is missing") {
		t.Errorf("verify <dir> with a missing member: exit %d\n%s", exitOf(err), stderr)
	}
}

func TestBundleCaptureFileSourceOffline(t *testing.T) {
	clearFocusEnv(t)
	t.Setenv("FOCUS_VERIFY_CACHE", filepath.Join(t.TempDir(), "cache.json"))
	originalNow := now
	now = func() time.Time { return time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC) }
	t.Cleanup(func() { now = originalNow })
	t.Chdir(t.TempDir())

	dumps := "dumps"
	if err := os.Mkdir(dumps, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string]string{"envelope": "tx_failed.env.txt", "result": "tx_failed.res.txt"} {
		b, err := os.ReadFile(filepath.Join(repoRoot(t), "pkg", "fuzz", "testdata", file))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dumps, testHash+"."+name+".xdr"), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	if stdout, stderr, err := run(t, "bundle", "capture", "offline", testHash,
		"--file-source", dumps, "--out", "out"); err != nil {
		t.Fatalf("offline capture: %v\n%s%s", err, stdout, stderr)
	}
	stdout, stderr, err := run(t, "bundle", "verify", filepath.Join("out", "offline.bundle.json"), "--file-source", dumps)
	if err != nil {
		t.Fatalf("offline verify: %v\n%s%s", err, stdout, stderr)
	}
	if !strings.Contains(stdout, "2 checked: 2 ok") {
		t.Errorf("offline verify:\n%s", stdout)
	}
}

// repoRoot finds the module root from the package directory, recorded
// before a test changes directory.
var packageDir, _ = os.Getwd()

func repoRoot(t *testing.T) string {
	t.Helper()
	root := filepath.Join(packageDir, "..", "..")
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatal(errors.New("cannot find the module root"))
	}
	return root
}

// exitOf is the exit code an error maps to.
func exitOf(err error) int {
	code, _ := ExitCode(err)
	return code
}
