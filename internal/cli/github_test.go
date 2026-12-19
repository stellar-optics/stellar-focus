package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestEscapeGitHubCommand(t *testing.T) {
	t.Parallel()

	data := "100% failed\r\nnext line"
	if got := escapeGitHubData(data); got != "100%25 failed%0D%0Anext line" {
		t.Errorf("escapeGitHubData = %q", got)
	}
	prop := "testdata/a:b,c.json\n%"
	if got := escapeGitHubProperty(prop); got != "testdata/a%3Ab%2Cc.json%0A%25" {
		t.Errorf("escapeGitHubProperty = %q", got)
	}
}

func TestWriteGitHubAnnotations(t *testing.T) {
	t.Parallel()

	report := &VerifyReport{Results: []VerifyItemResult{
		{Path: "testdata/a:b.json", Status: statusDrifted, DiffPaths: []string{"x", "y", "z", "w"}},
		{Path: "testdata/broken.json", Status: statusErrored, Error: "line1\nline2"},
		{Path: "testdata/ok.json", Status: statusMatched},
	}}
	var out bytes.Buffer
	if err := writeGitHub(&out, report); err != nil {
		t.Fatalf("writeGitHub() error = %v", err)
	}
	got := out.String()
	if !strings.Contains(got, "::error file=testdata/a%3Ab.json::drifted from the chain: x, y, z (+1 more)") {
		t.Errorf("annotation missing or malformed:\n%s", got)
	}
	if !strings.Contains(got, "::error file=testdata/broken.json::line1%0Aline2") {
		t.Errorf("errored annotation missing or malformed:\n%s", got)
	}
	if strings.Contains(got, "ok.json") {
		t.Errorf("matched fixture produced an annotation:\n%s", got)
	}
}

func TestStepSummaryOnlyWhenEnvIsSet(t *testing.T) {
	clearFocusEnv(t)

	report := &VerifyReport{
		Total: 3, Matched: 1, Drifted: 1, Skipped: 1,
		Results: []VerifyItemResult{
			{Path: "a.golden.json", Status: statusMatched},
			{Path: "b.golden.json", Status: statusDrifted, DiffPaths: []string{"x"}},
			{Path: "c.golden.json", Status: statusSkipped, Error: "captured with --sanitize"},
		},
	}

	t.Setenv("GITHUB_STEP_SUMMARY", "")
	if err := appendStepSummary(report); err != nil {
		t.Fatalf("appendStepSummary() error = %v", err)
	}

	summaryPath := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", summaryPath)
	if err := appendStepSummary(report); err != nil {
		t.Fatalf("appendStepSummary() error = %v", err)
	}
	data, err := os.ReadFile(summaryPath)
	if err != nil {
		t.Fatalf("reading summary: %v", err)
	}
	text := string(data)
	for _, want := range []string{
		"| Drifted | 1 |",
		"`b.golden.json`",
		"`c.golden.json` — captured with --sanitize",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("summary does not contain %q:\n%s", want, text)
		}
	}

	// --no-summary suppresses the table even when the env var is set.
	t.Setenv("GITHUB_STEP_SUMMARY", summaryPath)
	clearFocusEnv(t)
	dir := t.TempDir()
	src := sourceWithTx(t)
	withFake(t, src)
	fixture, err := golden.Build(fixtureXDR(t, "tx_failed.env.txt"), "TransactionEnvelope", "test", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, "env.golden.json"), fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	if _, _, err := run(t, "verify", dir, "--no-summary"); err != nil {
		t.Fatalf("verify error = %v", err)
	}
	after, err := os.ReadFile(summaryPath)
	if err != nil {
		t.Fatalf("reading summary: %v", err)
	}
	if string(after) != text {
		t.Error("--no-summary still appended to the step summary")
	}
}
