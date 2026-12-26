package cli

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestDiffIdenticalFixturesExitZero(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)

	dir := t.TempDir()
	captureIntoDir(t, dir)

	path := filepath.Join(dir, "envelope.golden.json")
	stdout, stderr, err := run(t, "diff", path, path)
	if err != nil {
		t.Fatalf("diff on identical fixtures: %v\nstderr: %s", err, stderr)
	}
	if !strings.Contains(stdout, "no differences") {
		t.Errorf("expected 'no differences', got:\n%s", stdout)
	}
}

func TestDiffDifferingFixturesExitsDrift(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)

	dir := t.TempDir()
	captureIntoDir(t, dir)
	leftPath := filepath.Join(dir, "envelope.golden.json")

	// Swap in a different, but still well-formed, transaction envelope XDR
	// so the two fixtures genuinely differ semantically rather than only in
	// metadata or formatting.
	otherXDR := fixtureXDR(t, "tx_success.env.txt")
	rightPath := filepath.Join(dir, "envelope-changed.golden.json")
	rightFixture, err := golden.Load(leftPath)
	if err != nil {
		t.Fatalf("loading fixture: %v", err)
	}
	rightFixture.XDR = otherXDR
	rightFixture.Decoded = nil
	if err := golden.Save(rightPath, rightFixture); err != nil {
		t.Fatalf("writing changed fixture: %v", err)
	}

	stdout, _, err := run(t, "diff", leftPath, rightPath)
	if err == nil {
		t.Fatal("expected diff to report drift when the fixtures differ")
	}
	if code, _ := ExitCode(err); code != ExitDrift {
		t.Errorf("exit code = %d, want ExitDrift (%d)", code, ExitDrift)
	}
	if !strings.Contains(stdout, "fixture(s) differ") {
		t.Errorf("expected a difference to be reported, got:\n%s", stdout)
	}
}

func TestDiffDirectoryVsDirectory(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)

	left := t.TempDir()
	captureIntoDir(t, left)
	right := t.TempDir()
	captureIntoDir(t, right)

	stdout, stderr, err := run(t, "diff", left, right)
	if err != nil {
		t.Fatalf("diff on identical directories: %v\nstderr: %s", err, stderr)
	}
	if !strings.Contains(stdout, "no differences") {
		t.Errorf("expected 'no differences', got:\n%s", stdout)
	}
}

func TestDiffJSONOutput(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)

	dir := t.TempDir()
	captureIntoDir(t, dir)
	path := filepath.Join(dir, "envelope.golden.json")

	stdout, stderr, err := run(t, "diff", path, path, "--json")
	if err != nil {
		t.Fatalf("diff --json: %v\nstderr: %s", err, stderr)
	}
	var reports []fixtureDiff
	if err := json.Unmarshal([]byte(stdout), &reports); err != nil {
		t.Fatalf("diff --json did not produce valid JSON: %v\noutput: %s", err, stdout)
	}
	if len(reports) != 0 {
		t.Errorf("expected no reports for identical fixtures, got %+v", reports)
	}
}

func TestDiffIgnorePathSuppressesMatchingChanges(t *testing.T) {
	src := sourceWithTx(t)
	withFake(t, src)

	dir := t.TempDir()
	captureIntoDir(t, dir)
	leftPath := filepath.Join(dir, "envelope.golden.json")

	otherXDR := fixtureXDR(t, "tx_success.env.txt")
	rightPath := filepath.Join(dir, "envelope-changed.golden.json")
	rightFixture, err := golden.Load(leftPath)
	if err != nil {
		t.Fatalf("loading fixture: %v", err)
	}
	rightFixture.XDR = otherXDR
	rightFixture.Decoded = nil
	if err := golden.Save(rightPath, rightFixture); err != nil {
		t.Fatalf("writing changed fixture: %v", err)
	}

	// Without an ignore, the two envelopes differ.
	stdoutNoIgnore, _, err := run(t, "diff", leftPath, rightPath)
	if err == nil {
		t.Fatal("expected a difference without --ignore-path")
	}
	if !strings.Contains(stdoutNoIgnore, "fixture(s) differ") {
		t.Fatalf("expected reported changes, got:\n%s", stdoutNoIgnore)
	}

	// Ignoring every top-level path the two envelopes differ on collapses
	// every change, proving --ignore-path is actually applied rather than
	// ignored.
	stdout, stderr, err := run(t, "diff", leftPath, rightPath,
		"--ignore-path", "Type", "--ignore-path", "FeeBump", "--ignore-path", "V1")
	if err != nil {
		t.Fatalf("diff with --ignore-path: %v\nstderr: %s\nno-ignore output:\n%s", err, stderr, stdoutNoIgnore)
	}
	if !strings.Contains(stdout, "no differences") {
		t.Fatalf("--ignore-path Tx should suppress every change, got:\n%s", stdout)
	}
}

func TestDiffExitCodeForUnreadablePath(t *testing.T) {
	_, _, err := run(t, "diff", "does-not-exist-left.golden.json", "does-not-exist-right.golden.json")
	if err == nil {
		t.Fatal("expected an error for an unreadable path")
	}
	if code, _ := ExitCode(err); code != ExitFailure {
		t.Errorf("exit code = %d, want ExitFailure (%d)", code, ExitFailure)
	}
}
