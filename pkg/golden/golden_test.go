package golden_test

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
	"github.com/stellar-optics/stellar-focus/pkg/fuzz"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// A real captured mainnet envelope, shared with the sibling repositories.
func envelope(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "pkg", "fuzz", "testdata", "tx_failed.env.txt"))
	if err != nil {
		t.Fatalf("reading fixture: %v", err)
	}
	return strings.TrimSpace(string(b))
}

func TestWithCustomNormalizerRedactsByPath(t *testing.T) {
	wasUpdating := golden.Update()
	if err := flag.Set("focus.update", "true"); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = flag.Set("focus.update", strconv.FormatBool(wasUpdating)) }()

	dir := t.TempDir()
	normalizer := golden.WithCustomNormalizer(func(path string, value any) any {
		if strings.HasSuffix(path, "/Amount") {
			return "<redacted>"
		}
		return value
	})
	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir), normalizer)
	if !g.Assert("env", buildEnvelope(t, 100)) {
		t.Fatalf("recording normalized fixture failed: %s", tb.Output())
	}

	fixture, err := golden.Load(filepath.Join(dir, "env.golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(fixture.Decoded, []byte("redacted")) {
		t.Fatalf("decoded fixture did not redact Amount by path: %s", fixture.Decoded)
	}

	if err := flag.Set("focus.update", "false"); err != nil {
		t.Fatal(err)
	}
	tb = focustest.New()
	if !golden.New(tb, golden.WithDir(dir), normalizer).Assert("env", buildEnvelope(t, 200)) {
		t.Fatalf("custom normalizer was not used during comparison: %s", tb.Output())
	}
}

func TestBuildAndSaveRoundTrip(t *testing.T) {
	t.Parallel()

	env := envelope(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "envelope.golden.json")

	fixture, err := golden.Build(env, "TransactionEnvelope", "a failed Soroban call", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	loaded, err := golden.Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.XDR != env {
		t.Error("the stored XDR does not round-trip")
	}
	if loaded.Type != "TransactionEnvelope" {
		t.Errorf("Type = %q, want TransactionEnvelope", loaded.Type)
	}
	if loaded.Format != golden.FormatVersion {
		t.Errorf("Format = %q, want %q", loaded.Format, golden.FormatVersion)
	}
	if loaded.Description != "a failed Soroban call" {
		t.Errorf("Description = %q", loaded.Description)
	}
}

// TestGoldenFileIsReviewable is the reason this format exists: a reviewer
// must be able to see in a pull-request diff what actually changed.
func TestGoldenFileIsReviewable(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "env.golden.json")

	fixture, err := golden.Build(envelope(t), "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading file: %v", err)
	}
	content := string(raw)

	// It must be valid, indented, line-oriented JSON.
	if !json.Valid(raw) {
		t.Fatal("golden file is not valid JSON")
	}
	if lines := strings.Count(content, "\n"); lines < 20 {
		t.Errorf("golden file has only %d lines; a one-line blob is not reviewable", lines)
	}
	if !strings.HasSuffix(content, "\n") {
		t.Error("golden file does not end with a newline")
	}

	// The decoded section must carry real field names a reviewer recognises,
	// not just the base64.
	for _, want := range []string{`"decoded"`, `"SourceAccount"`, `"Operations"`, `"type"`} {
		if !strings.Contains(content, want) {
			t.Errorf("golden file does not contain %q; the diff would not be reviewable", want)
		}
	}
	// Enriched values must survive, so a changed amount reads as an amount.
	if !strings.Contains(content, "G") {
		t.Error("golden file contains no strkey address")
	}
}

func TestAssertPassesAgainstMatchingGolden(t *testing.T) {
	t.Parallel()

	env := envelope(t)
	dir := t.TempDir()

	fixture, err := golden.Build(env, "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, "env.golden.json"), fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir))
	if !g.Assert("env", env) {
		t.Errorf("Assert() failed against a matching golden file:\n%s", tb.Output())
	}
}

// TestAssertFailureShowsDiffAndRemedy checks the two things a stale golden
// file must tell you: what changed, and how to re-record it.
func TestAssertFailureShowsDiffAndRemedy(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	stored := buildEnvelope(t, 100)
	actual := buildEnvelope(t, 200)

	fixture, err := golden.Build(stored, "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, "env.golden.json"), fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir))
	if g.Assert("env", actual) {
		t.Fatal("Assert() passed against a stale golden file")
	}

	out := tb.Output()
	if !strings.Contains(out, "Body.PaymentOp.Amount") {
		t.Errorf("failure does not show which field changed:\n%s", out)
	}
	if !strings.Contains(out, "is out of date") || !strings.Contains(out, "-focus.update") {
		t.Errorf("failure does not say how to re-record the fixture:\n%s", out)
	}
}

// TestWithCustomNormalizerRedactsAMatchingPath checks that a normalizer
// which blanks out every node whose path mentions "amount" makes two
// envelopes that genuinely differ only in that amount compare equal.
func TestWithCustomNormalizerRedactsAMatchingPath(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	stored := buildEnvelope(t, 100)
	actual := buildEnvelope(t, 200)

	fixture, err := golden.Build(stored, "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, "env.golden.json"), fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	redactAmounts := golden.WithCustomNormalizer(func(path string, value any) any {
		if strings.Contains(strings.ToLower(path), "amount") {
			return "REDACTED"
		}
		return value
	})

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir), redactAmounts)
	if !g.Assert("env", actual) {
		t.Errorf("custom normalizer did not redact the differing amount:\n%s", tb.Output())
	}
}

// TestWithCustomNormalizerStillCatchesOtherDifferences checks that a
// normalizer narrowly targeting one path leaves every other difference to
// fail the comparison as usual.
func TestWithCustomNormalizerStillCatchesOtherDifferences(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	stored := buildEnvelopeSeq(t, 111, 100)
	actual := buildEnvelopeSeq(t, 222, 200)

	fixture, err := golden.Build(stored, "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, "env.golden.json"), fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	redactSequence := golden.WithCustomNormalizer(func(path string, value any) any {
		if strings.Contains(strings.ToLower(path), "seqnum") {
			return "REDACTED"
		}
		return value
	})

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir), redactSequence)
	if g.Assert("env", actual) {
		t.Fatal("Assert() passed even though the amount, which the normalizer does not touch, differs")
	}
}

// TestRequireStopsTheTestOnFailure is the fatal counterpart of Assert: the
// same diagnostic, delivered as one fatal message so a test that stops
// still shows the reader everything.
func TestRequireStopsTheTestOnFailure(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	stored := buildEnvelope(t, 100)
	actual := buildEnvelope(t, 200)

	fixture, err := golden.Build(stored, "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, "env.golden.json"), fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir))
	if g.Require("env", actual) {
		t.Fatal("Require() passed against a stale golden file")
	}

	if len(tb.Fatals) == 0 {
		t.Fatalf("the failure was not reported fatally:\n%s", tb.Output())
	}
	if len(tb.Errors) != 0 {
		t.Errorf("the failure was also reported through Errorf:\n%s", tb.Output())
	}

	out := tb.Output()
	for _, want := range []string{"Body.PaymentOp.Amount", "is out of date", "-focus.update"} {
		if !strings.Contains(out, want) {
			t.Errorf("the fatal message does not contain %q:\n%s", want, out)
		}
	}
}

// TestRequirePassesAgainstAMatchingGolden checks the ordinary case: a
// fixture that matches says nothing at all.
func TestRequirePassesAgainstAMatchingGolden(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	env := buildEnvelope(t, 100)

	fixture, err := golden.Build(env, "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, "env.golden.json"), fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	tb := focustest.New()
	if !golden.New(tb, golden.WithDir(dir)).Require("env", env) {
		t.Errorf("Require() failed against a matching golden file:\n%s", tb.Output())
	}
	if tb.Failed() {
		t.Errorf("a matching fixture reported a failure:\n%s", tb.Output())
	}
}

// TestAssertMissingFileExplainsHowToCreateIt covers the first run of a new
// golden test, where a bare "no such file" would be unhelpful.
func TestAssertMissingFileExplainsHowToCreateIt(t *testing.T) {
	t.Parallel()

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(t.TempDir()))
	if g.Assert("absent", envelope(t)) {
		t.Fatal("Assert() passed against a missing golden file")
	}

	msg, err := tb.Message()
	if err != nil {
		t.Fatalf("%v", err)
	}
	for _, want := range []string{"does not exist yet", "-focus.update"} {
		if !strings.Contains(msg, want) {
			t.Errorf("message does not contain %q:\n%s", want, msg)
		}
	}
}

func TestAssertHonoursIgnoreOptions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()

	stored := buildEnvelopeSeq(t, 111, 100)
	actual := buildEnvelopeSeq(t, 222, 100)

	fixture, err := golden.Build(stored, "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, "env.golden.json"), fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir), golden.WithNoiseSuppression(false),
		golden.WithOptions(focus.IgnoreSequence()))
	if !g.Assert("env", actual) {
		t.Errorf("ignore option was not applied:\n%s", tb.Output())
	}
}

func TestAssertSuppressesSequenceNoiseByDefault(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	stored := buildEnvelopeSeq(t, 111, 100)
	actual := buildEnvelopeSeq(t, 222, 100)
	fixture, err := golden.Build(stored, "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, "env.golden.json"), fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	tb := focustest.New()
	if !golden.New(tb, golden.WithDir(dir)).Assert("env", actual) {
		t.Errorf("default noise suppression did not normalize sequence number:\n%s", tb.Output())
	}
}

// TestWithDiffContextControlsFailureContext checks that a golden mismatch
// shows only the requested number of unchanged fields around the difference,
// and says how many were left out.
func TestWithDiffContextControlsFailureContext(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeGolden(t, dir, "env", buildEnvelope(t, 100))

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir), golden.WithDiffContext(1))
	if g.Assert("env", buildEnvelope(t, 200)) {
		t.Fatal("Assert() passed against a stale golden file")
	}

	out := tb.Output()
	if !strings.Contains(out, "Body.PaymentOp.Asset = native") {
		t.Errorf("one context line does not show the neighboring asset field:\n%s", out)
	}
	if strings.Contains(out, "Body.PaymentOp.Destination =") {
		t.Errorf("one context line showed a field beyond the window:\n%s", out)
	}
	if !strings.Contains(out, "unchanged field(s) omitted") {
		t.Errorf("the message does not note the omitted context:\n%s", out)
	}

	tb = focustest.New()
	g = golden.New(tb, golden.WithDir(dir), golden.WithDiffContext(0))
	if g.Assert("env", buildEnvelope(t, 200)) {
		t.Fatal("Assert() passed against a stale golden file")
	}
	out = tb.Output()
	if strings.Contains(out, "Body.PaymentOp.Asset = native") {
		t.Errorf("zero context lines still showed a neighboring field:\n%s", out)
	}
	if !strings.Contains(out, "Body.PaymentOp.Amount") {
		t.Errorf("zero context lines dropped the difference itself:\n%s", out)
	}
}

func TestPath(t *testing.T) {
	t.Parallel()

	g := golden.New(focustest.New(), golden.WithDir("fixtures"), golden.WithSuffix(".gold"))

	tests := []struct{ name, want string }{
		{"payment", filepath.Join("fixtures", "payment.gold")},
		{"payment.gold", filepath.Join("fixtures", "payment.gold")},
	}
	for _, tc := range tests {
		got, err := g.Path(tc.name)
		if err != nil {
			t.Errorf("Path(%q) error = %v", tc.name, err)
			continue
		}
		if got != tc.want {
			t.Errorf("Path(%q) = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// writeGolden records a fixture under a name, exactly as a golden test would
// have recorded it.
func writeGolden(t *testing.T, dir, name, xdr string) {
	t.Helper()

	fixture, err := golden.Build(xdr, "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(filepath.Join(dir, name+".golden.json"), fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
}

// TestAssertAllPassesWhenEveryCaseMatches is the ordinary case: a table of
// fixtures that all still match.
func TestAssertAllPassesWhenEveryCaseMatches(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeGolden(t, dir, "payment_v1", buildEnvelope(t, 100))
	writeGolden(t, dir, "payment_v2", buildEnvelope(t, 200))

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir))

	cases := []golden.Case{
		{Name: "payment_v1", Value: buildEnvelope(t, 100), Description: "the first payment"},
		{Name: "payment_v2", Value: buildEnvelope(t, 200)},
	}
	if !g.AssertAll(cases) {
		t.Errorf("AssertAll() failed against matching golden files:\n%s", tb.Output())
	}
	if tb.Failed() {
		t.Errorf("AssertAll() reported a failure for a table that matched:\n%s", tb.Output())
	}
}

// TestAssertAllReportsTheFailingCaseWithItsIndexAndDescription is the reason
// the table exists: a failure must say which entry failed, without the
// reader scanning filenames.
func TestAssertAllReportsTheFailingCaseWithItsIndexAndDescription(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeGolden(t, dir, "payment_v1", buildEnvelope(t, 100))
	writeGolden(t, dir, "payment_v2", buildEnvelope(t, 100))
	writeGolden(t, dir, "payment_v3", buildEnvelope(t, 300))

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir))

	cases := []golden.Case{
		{Name: "payment_v1", Value: buildEnvelope(t, 100), Description: "the first payment"},
		{Name: "payment_v2", Value: buildEnvelope(t, 200), Description: "a payment that moved"},
		{Name: "payment_v3", Value: buildEnvelope(t, 300)},
	}
	if g.AssertAll(cases) {
		t.Fatal("AssertAll() passed with a drifted case in the table")
	}

	out := tb.Output()
	for _, want := range []string{
		"table summary",
		"[1/3] payment_v1: ok",
		"[2/3] payment_v2: DRIFTED",
		"[3/3] payment_v3: ok",
		"a payment that moved",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("failure output does not contain %q:\n%s", want, out)
		}
	}
	// The diff itself must still be there: the summary says which entry
	// failed, the diff says what changed.
	if !strings.Contains(out, "Body.PaymentOp.Amount") {
		t.Errorf("failure output does not show what changed:\n%s", out)
	}
}

// TestAssertAllRunsEveryCaseAfterAFailure checks that a broken entry does not
// hide the rest of the table.
func TestAssertAllRunsEveryCaseAfterAFailure(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeGolden(t, dir, "payment_v1", buildEnvelope(t, 100))
	writeGolden(t, dir, "payment_v2", buildEnvelope(t, 100))
	writeGolden(t, dir, "payment_v3", buildEnvelope(t, 100))

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir))

	cases := []golden.Case{
		{Name: "payment_v1", Value: buildEnvelope(t, 900)},
		{Name: "payment_v2", Value: buildEnvelope(t, 100)},
		{Name: "payment_v3", Value: buildEnvelope(t, 800)},
	}
	if g.AssertAll(cases) {
		t.Fatal("AssertAll() passed with two drifted cases in the table")
	}

	out := tb.Output()
	if !strings.Contains(out, "[1/3] payment_v1: DRIFTED") {
		t.Errorf("the first broken case is not reported:\n%s", out)
	}
	if !strings.Contains(out, "[3/3] payment_v3: DRIFTED") {
		t.Errorf("the last case did not run after an earlier failure:\n%s", out)
	}
	if !strings.Contains(out, "[2/3] payment_v2: ok") {
		t.Errorf("the passing case is not reported:\n%s", out)
	}
	if got := strings.Count(out, "is out of date"); got != 2 {
		t.Errorf("reported %d stale fixtures, want 2:\n%s", got, out)
	}
}

// TestAssertAllMergesCaseOptionsWithSuiteOptions checks that a case can ask
// for its own rules without losing the suite's.
func TestAssertAllMergesCaseOptionsWithSuiteOptions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeGolden(t, dir, "volatile", buildEnvelopeSeq(t, 111, 100))
	writeGolden(t, dir, "strict", buildEnvelopeSeq(t, 111, 100))

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir), golden.WithNoiseSuppression(false))

	cases := []golden.Case{
		{
			Name:    "volatile",
			Value:   buildEnvelopeSeq(t, 222, 100),
			Options: []focus.Option{focus.IgnoreSequence()},
		},
		{Name: "strict", Value: buildEnvelopeSeq(t, 222, 100)},
	}
	if g.AssertAll(cases) {
		t.Fatal("AssertAll() passed although one case asked for no rules at all")
	}

	out := tb.Output()
	if !strings.Contains(out, "[1/2] volatile: ok") {
		t.Errorf("the per-case option was not applied:\n%s", out)
	}
	if !strings.Contains(out, "[2/2] strict: DRIFTED") {
		t.Errorf("the suite's options were not applied to the second case:\n%s", out)
	}
}

// TestAssertAllKeepsTheSuiteOptions checks that a case's own options add to
// the suite's rather than replacing them: here the suite ignores the
// sequence number and the case ignores the fee, so dropping either one leaves
// a difference behind.
func TestAssertAllKeepsTheSuiteOptions(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeGolden(t, dir, "env", buildEnvelopeWith(t, 111, 100, 100))

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir), golden.WithNoiseSuppression(false),
		golden.WithOptions(focus.IgnoreSequence()))

	cases := []golden.Case{
		{
			Name:    "env",
			Value:   buildEnvelopeWith(t, 222, 200, 100),
			Options: []focus.Option{focus.IgnorePaths("**.Fee")},
		},
	}
	if !g.AssertAll(cases) {
		t.Errorf("the suite's option was dropped when the case had its own:\n%s", tb.Output())
	}
}

// TestAssertAllReportsAMissingFixturePerCase covers the first run of a new
// table, where one of the fixtures has not been recorded yet.
func TestAssertAllReportsAMissingFixturePerCase(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeGolden(t, dir, "present", buildEnvelope(t, 100))

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir))

	cases := []golden.Case{
		{Name: "present", Value: buildEnvelope(t, 100)},
		{Name: "absent", Value: buildEnvelope(t, 200)},
	}
	if g.AssertAll(cases) {
		t.Fatal("AssertAll() passed with a fixture that does not exist")
	}

	out := tb.Output()
	if !strings.Contains(out, "[2/2] absent: DRIFTED") {
		t.Errorf("the missing fixture is not reported as a failed case:\n%s", out)
	}
	if !strings.Contains(out, "does not exist yet") {
		t.Errorf("the missing fixture does not say how to create it:\n%s", out)
	}
}

// TestAssertAllSkipsFocusignoredFixtures checks that a fixture still being
// worked on can sit beside the real ones without being verified: the fixture
// root's .focusignore lists it, and the table leaves it out.
func TestAssertAllSkipsFocusignoredFixtures(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	writeGolden(t, dir, "payment_v1", buildEnvelope(t, 100))
	writeGolden(t, dir, "payment_v2", buildEnvelope(t, 100))
	writeGolden(t, filepath.Join(dir, "records"), "payment_draft", buildEnvelope(t, 100))
	writeGolden(t, filepath.Join(dir, "experimental"), "payment_v3", buildEnvelope(t, 100))

	// A literal rule, a wildcard that has to match a name at any depth, and a
	// path rule reaching into a directory.
	ignores := "# fixtures not ready for CI\n" +
		"payment_v2.golden.json\n" +
		"*_draft.golden.json\n" +
		"experimental/**\n"
	if err := os.WriteFile(filepath.Join(dir, ".focusignore"), []byte(ignores), 0o600); err != nil {
		t.Fatalf("writing .focusignore: %v", err)
	}

	// Every ignored fixture would fail if it were checked, so a table that
	// passes is a table that left them out.
	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir))
	if !g.AssertAll([]golden.Case{
		{Name: "payment_v1", Value: buildEnvelope(t, 100)},
		{Name: "payment_v2", Value: buildEnvelope(t, 900)},
		{Name: "records/payment_draft", Value: buildEnvelope(t, 900)},
		{Name: "experimental/payment_v3", Value: buildEnvelope(t, 900)},
	}) {
		t.Fatalf("AssertAll() checked a fixture listed in .focusignore:\n%s", tb.Output())
	}
	if out := tb.Output(); strings.Contains(out, "payment_v2") ||
		strings.Contains(out, "payment_draft") || strings.Contains(out, "payment_v3") {
		t.Errorf("an ignored fixture was checked:\n%s", out)
	}

	// The fixtures that are not ignored are still verified, and the ignored
	// ones do not even take up a place in the table's summary.
	tb = focustest.New()
	g = golden.New(tb, golden.WithDir(dir))
	if g.AssertAll([]golden.Case{
		{Name: "payment_v1", Value: buildEnvelope(t, 200)},
		{Name: "experimental/payment_v3", Value: buildEnvelope(t, 900)},
	}) {
		t.Fatal("AssertAll() passed with a drifted fixture that is not ignored")
	}
	out := tb.Output()
	if !strings.Contains(out, "[1/1] payment_v1: DRIFTED") {
		t.Errorf("the non-ignored fixture was not verified on its own:\n%s", out)
	}
	if strings.Contains(out, "payment_v3") {
		t.Errorf("the ignored case was still counted in the table:\n%s", out)
	}
}

// TestAssertAllOnAnEmptyTable checks that an empty table is a pass, not a
// failure: there is nothing to be wrong with.
func TestAssertAllOnAnEmptyTable(t *testing.T) {
	t.Parallel()

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(t.TempDir()))

	if !g.AssertAll(nil) {
		t.Error("AssertAll() failed for an empty table")
	}
	if tb.Failed() {
		t.Errorf("an empty table reported a failure:\n%s", tb.Output())
	}
}

// TestLoadRejectsAnUnknownFormat guards against silently misreading a file
// written by a future version.
func TestLoadRejectsAnUnknownFormat(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "future.golden.json")
	if err := os.WriteFile(path,
		[]byte(`{"format":"focus/v99","type":"TransactionEnvelope","xdr":"AAAA"}`), 0o600); err != nil {
		t.Fatalf("writing file: %v", err)
	}

	if _, err := golden.Load(path); err == nil {
		t.Fatal("Load() accepted an unknown format version")
	} else if !strings.Contains(err.Error(), "focus/v99") {
		t.Errorf("error does not name the offending version: %v", err)
	}
}

func TestLoadRejectsAFixtureWithNoXDR(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "empty.golden.json")
	if err := os.WriteFile(path, []byte(`{"format":"focus/v1","type":"X"}`), 0o600); err != nil {
		t.Fatalf("writing file: %v", err)
	}

	if _, err := golden.Load(path); err == nil {
		t.Fatal("Load() accepted a fixture with no xdr field")
	}
}

// TestUpdateFlagIsRegistered checks the documented convention is actually
// wired into the flag set, since a silently-missing flag would make every
// golden file impossible to re-record.
func TestUpdateFlagIsRegistered(t *testing.T) {
	t.Parallel()

	if golden.Update() {
		t.Skip("suite is running with -focus.update")
	}
	// Update() returning false without panicking is the check; the flag is
	// registered at package init and would panic on a duplicate name.
}

// TestRefreshRendersTheDecodedSectionAgain is what the refresh is for: the
// decoded tree of a stored fixture goes stale when the formatter changes, and
// re-recording the fixture to fix it would re-record the data too.
func TestRefreshRendersTheDecodedSectionAgain(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "env.golden.json")

	fixture, err := golden.Build(envelope(t), "TransactionEnvelope", "a failed Soroban call", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	fixture.Decoded = json.RawMessage(`{"stale": true}`)
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	changed, err := golden.Refresh(path)
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if !changed {
		t.Error("Refresh() reported no change for a stale fixture")
	}

	refreshed, err := golden.Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if strings.Contains(string(refreshed.Decoded), "stale") {
		t.Errorf("the decoded section was not refreshed:\n%s", refreshed.Decoded)
	}
	// Everything but the decoded section keeps its value.
	if refreshed.XDR != fixture.XDR {
		t.Error("the refresh changed the XDR")
	}
	if refreshed.Type != fixture.Type {
		t.Errorf("the refresh changed the type: %q", refreshed.Type)
	}
	if refreshed.Description != fixture.Description {
		t.Errorf("the refresh changed the description: %q", refreshed.Description)
	}
}

// TestRefreshLeavesACurrentFixtureAlone checks that a refresh is safe to run
// over a whole directory: nothing changes, so nothing is written.
func TestRefreshLeavesACurrentFixtureAlone(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "env.golden.json")

	fixture, err := golden.Build(envelope(t), "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading file: %v", err)
	}

	changed, err := golden.Refresh(path)
	if err != nil {
		t.Fatalf("Refresh() error = %v", err)
	}
	if changed {
		t.Error("Refresh() changed a fixture that was already current")
	}

	after, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading file: %v", err)
	}
	if string(before) != string(after) {
		t.Error("the file was rewritten even though nothing changed")
	}
}

// TestRefreshReportsAFixtureItCannotDecode checks that a fixture whose XDR
// does not decode is reported rather than quietly left stale.
func TestRefreshReportsAFixtureItCannotDecode(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "broken.golden.json")

	fixture, err := golden.Build(envelope(t), "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	fixture.XDR = "!!! not xdr !!!"
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	if _, err := golden.Refresh(path); err == nil {
		t.Fatal("Refresh() returned no error for a fixture it could not decode")
	} else if !strings.Contains(err.Error(), "decoding") {
		t.Errorf("the error does not say what went wrong: %v", err)
	}
}

func TestNewProvenanceFillsTheKnownPassphrase(t *testing.T) {
	t.Parallel()

	at := time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		network string
		want    string
	}{
		{"testnet", "Test SDF Network ; September 2015"},
		{"mainnet", "Public Global Stellar Network ; September 2015"},
		{"futurenet", "Test SDF Future Network ; October 2022"},
		{"standalone", ""},
	}
	for _, tc := range tests {
		p := golden.NewProvenance(tc.network, "https://rpc.example", 1, "abc", at)
		if p.NetworkPassphrase != tc.want {
			t.Errorf("NewProvenance(%q).NetworkPassphrase = %q, want %q", tc.network, p.NetworkPassphrase, tc.want)
		}
		if got := golden.PassphraseFor(tc.network); got != tc.want {
			t.Errorf("PassphraseFor(%q) = %q, want %q", tc.network, got, tc.want)
		}
	}
}

// TestFuzzSeedsAreBuiltFromARealGoldenFixture checks that the deserializer
// fuzz corpus starts from a fixture this package actually writes: the valid
// seeds must carry the captured envelope, not a hand-written stub. A fuzz
// target seeded with bytes its own encoder cannot produce would teach the
// parser nothing.
func TestFuzzSeedsAreBuiltFromARealGoldenFixture(t *testing.T) {
	t.Parallel()

	env := envelope(t)
	seeded := map[golden.Format]bool{}

	for _, seed := range fuzz.GoldenSeeds() {
		if !strings.HasPrefix(seed.Name, "valid/") {
			continue
		}
		serializer, err := golden.SerializerFor(seed.Format)
		if err != nil {
			t.Fatalf("SerializerFor(%q) error = %v", seed.Format, err)
		}
		fixture, err := serializer.Unmarshal(seed.Data)
		if err != nil {
			t.Errorf("the %s seed does not deserialize: %v", seed.Format, err)
			continue
		}
		if fixture.XDR != env || fixture.Type != "TransactionEnvelope" {
			continue
		}
		seeded[seed.Format] = true
	}

	for _, format := range []golden.Format{golden.JSON, golden.YAML, golden.Text} {
		if !seeded[format] {
			t.Errorf("the fuzz corpus has no valid %s fixture built from the captured envelope", format)
		}
	}
}

func TestPassphraseIsWrittenAndReadBack(t *testing.T) {
	t.Parallel()

	const passphrase = "Standalone Network ; February 2017"
	provenance := golden.NewProvenance("standalone", "http://localhost:8000/rpc", 7, "abc",
		time.Date(2026, 8, 5, 12, 0, 0, 0, time.UTC))
	provenance.NetworkPassphrase = passphrase

	fixture, err := golden.Build(envelope(t), "TransactionEnvelope", "", provenance)
	if err != nil {
		t.Fatalf("Build() error = %v", err)
	}
	path := filepath.Join(t.TempDir(), "envelope.golden.json")
	if err := golden.Save(path, fixture); err != nil {
		t.Fatalf("Save() error = %v", err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	if !strings.Contains(string(raw), `"networkPassphrase": "Standalone Network ; February 2017"`) {
		t.Errorf("the passphrase is not in the file:\n%s", raw)
	}

	loaded, err := golden.Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if loaded.Captured == nil || loaded.Captured.NetworkPassphrase != passphrase {
		t.Errorf("loaded provenance = %+v, want passphrase %q", loaded.Captured, passphrase)
	}
}

// TestSummaryTableWithColor verifies that red ANSI color codes are applied to
// DRIFTED and MISSING statuses when useColor is true (issue #346).
func TestSummaryTableWithColor(t *testing.T) {
	t.Parallel()

	rows := []golden.SummaryRow{
		{Name: "payment_v20.json", Status: "DRIFTED", Paths: "tx.fee, tx.signatures[0].hint"},
		{Name: "soroban_invoke.json", Status: "MISSING", Paths: "<file not found on disk>"},
		{Name: "claimable_bal.json", Status: "DRIFTED", Paths: "meta.v3.changes[2].amount"},
	}

	var buf bytes.Buffer
	golden.RenderSummaryRows(&buf, rows, 45, 3, true)

	out := buf.String()
	if !strings.Contains(out, "FAILED GOLDEN FIXTURES (3 / 45):") {
		t.Errorf("output missing header:\n%s", out)
	}
	if !strings.Contains(out, "\033[31m") {
		t.Errorf("expected ANSI red code in colored table output:\n%s", out)
	}
	if !strings.Contains(out, "\033[0m") {
		t.Errorf("expected ANSI reset code in colored table output:\n%s", out)
	}
	if !strings.Contains(out, "payment_v20.json") {
		t.Errorf("missing fixture name in output:\n%s", out)
	}
	if !strings.Contains(out, "tx.fee, tx.signatures[0].hint") {
		t.Errorf("missing differing field paths in output:\n%s", out)
	}
}

// TestSummaryTableWithoutColor verifies that no ANSI escape codes are emitted
// when useColor is false (issue #346).
func TestSummaryTableWithoutColor(t *testing.T) {
	t.Parallel()

	rows := []golden.SummaryRow{
		{Name: "payment_v20.json", Status: "DRIFTED", Paths: "tx.fee"},
		{Name: "soroban_invoke.json", Status: "MISSING", Paths: "<file not found on disk>"},
	}

	var buf bytes.Buffer
	golden.RenderSummaryRows(&buf, rows, 45, 2, false)

	out := buf.String()
	if strings.Contains(out, "\033[") {
		t.Errorf("ANSI escape codes found in uncolored table output:\n%s", out)
	}
	if !strings.Contains(out, "DRIFTED") || !strings.Contains(out, "MISSING") {
		t.Errorf("expected plain status text in uncolored table output:\n%s", out)
	}
}

// TestAssertAllSummaryTableOnFailure verifies that AssertAll emits the
// FAILED GOLDEN FIXTURES table when assertions fail (issue #346).
func TestAssertAllSummaryTableOnFailure(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir))

	env := buildEnvelope(t, 100)

	cases := []golden.Case{
		{Name: "payment_v20", Value: env},
		{Name: "soroban_invoke", Value: env},
	}
	ok := g.AssertAll(cases)
	if ok {
		t.Fatal("AssertAll() returned true; want false (both fixtures are missing)")
	}

	out := tb.Output()
	if !strings.Contains(out, "FAILED GOLDEN FIXTURES (2 / 2):") {
		t.Errorf("output does not contain summary table header:\n%s", out)
	}
	if !strings.Contains(out, "payment_v20") || !strings.Contains(out, "soroban_invoke") {
		t.Errorf("output does not contain fixture names:\n%s", out)
	}
	if !strings.Contains(out, "MISSING") {
		t.Errorf("output does not contain MISSING status:\n%s", out)
	}
	if !strings.Contains(out, "Run 'go test -focus.update' to accept new values.") {
		t.Errorf("output does not contain re-record hint:\n%s", out)
	}
}

// recordingRunner wraps *testing.T and records the subtest names a parallel
// table asks it to run.
type recordingRunner struct {
	*testing.T
	mu    sync.Mutex
	names []string
}

func (r *recordingRunner) Run(name string, f func(*testing.T)) bool {
	r.mu.Lock()
	r.names = append(r.names, name)
	r.mu.Unlock()
	return r.T.Run(name, f)
}

func (r *recordingRunner) recordedNames() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.names...)
}

// TestAssertAllParallelUsesSubtestsWhenSupported checks that a parallel table
// runs as a subtest group when the test value supports Run, which is what lets
// go test name the work and schedule it with t.Parallel.
func TestAssertAllParallelUsesSubtestsWhenSupported(t *testing.T) {
	dir := t.TempDir()
	writeGolden(t, dir, "parallel_a", buildEnvelope(t, 100))
	writeGolden(t, dir, "parallel_b", buildEnvelope(t, 200))

	runner := &recordingRunner{T: t}
	g := golden.New(runner, golden.WithDir(dir))
	cases := []golden.Case{
		{Name: "parallel_a", Value: buildEnvelope(t, 100)},
		{Name: "parallel_b", Value: buildEnvelope(t, 200)},
	}
	if !g.AssertAllParallel(cases) {
		t.Fatalf("AssertAllParallel() failed for matching fixtures")
	}
	names := runner.recordedNames()
	if len(names) != 1 || names[0] != "golden table" {
		t.Fatalf("subtest group names = %v, want [golden table]", names)
	}
}

// TestAssertAllParallelTracksIgnoreRulesConcurrently exercises the goroutine
// fallback with shared tracked-rule state. Run under -race, it guards the
// result collector and hit counter used by parallel tables.
func TestAssertAllParallelTracksIgnoreRulesConcurrently(t *testing.T) {
	const casesCount = 16

	dir := t.TempDir()
	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir),
		golden.WithNoiseSuppression(false),
		golden.WithIgnorePaths("**.SeqNum"))

	cases := make([]golden.Case, 0, casesCount)
	for i := 0; i < casesCount; i++ {
		name := fmt.Sprintf("parallel_%02d", i)
		writeGolden(t, dir, name, buildEnvelopeSeq(t, int64(100+i), 100))
		cases = append(cases, golden.Case{
			Name:  name,
			Value: buildEnvelopeSeq(t, int64(200+i), 100),
		})
	}

	if !g.AssertAllParallel(cases) {
		t.Fatalf("AssertAllParallel() failed although every case was ignored:\n%s", tb.Output())
	}
	rules := g.TrackedRules()
	if len(rules) != 1 {
		t.Fatalf("TrackedRules() returned %d rules, want 1", len(rules))
	}
	if rules[0].Hits != casesCount {
		t.Errorf("tracked rule hits = %d, want %d", rules[0].Hits, casesCount)
	}
}

// TestAssertAllParallelSummaryTableOnFailure verifies that AssertAllParallel
// emits the summary table on failure (issue #346).
func TestAssertAllParallelSummaryTableOnFailure(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir))

	env := buildEnvelope(t, 100)

	cases := []golden.Case{
		{Name: "parallel_case_1", Value: env},
		{Name: "parallel_case_2", Value: env},
	}
	ok := g.AssertAllParallel(cases)
	if ok {
		t.Fatal("AssertAllParallel() returned true; want false")
	}

	out := tb.Output()
	if !strings.Contains(out, "FAILED GOLDEN FIXTURES (2 / 2):") {
		t.Errorf("output does not contain summary table header:\n%s", out)
	}
	if !strings.Contains(out, "parallel_case_1") || !strings.Contains(out, "parallel_case_2") {
		t.Errorf("output does not contain fixture names:\n%s", out)
	}
}

// TestWithAutoCompressWritesAndReadsCompressedFixture checks that a large
// fixture is stored in compressed form, a stale uncompressed sibling is
// removed, and a normal assertion still finds it.
func TestWithAutoCompressWritesAndReadsCompressedFixture(t *testing.T) {
	wasUpdating := golden.Update()
	if err := flag.Set("focus.update", "true"); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = flag.Set("focus.update", strconv.FormatBool(wasUpdating)) }()

	dir := t.TempDir()
	env := buildEnvelope(t, 100)
	plain := filepath.Join(dir, "env.golden.json")
	if err := os.WriteFile(plain, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	tb := focustest.New()
	g := golden.New(tb, golden.WithDir(dir), golden.WithAutoCompress(16, golden.AutoCompressZstd))
	if !g.Assert("env", env) {
		t.Fatalf("recording compressed fixture failed: %s", tb.Output())
	}
	compressed := plain + golden.ZstdSuffix
	if _, err := os.Stat(compressed); err != nil {
		t.Fatalf("compressed fixture missing: %v", err)
	}
	if _, err := os.Stat(plain); !os.IsNotExist(err) {
		t.Errorf("stale uncompressed fixture still present (err=%v)", err)
	}

	if err := flag.Set("focus.update", "false"); err != nil {
		t.Fatal(err)
	}
	tb = focustest.New()
	if !golden.New(tb, golden.WithDir(dir)).Assert("env", env) {
		t.Fatalf("reading compressed fixture failed: %s", tb.Output())
	}
}

// TestWithYAMLWrapWrapsTheXDRPayload checks that WithYAMLWrap writes a long
// payload as a wrapped block scalar that reads back, and that without it the
// payload stays on one line.
func TestWithYAMLWrapWrapsTheXDRPayload(t *testing.T) {
	wasUpdating := golden.Update()
	if err := flag.Set("focus.update", "true"); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = flag.Set("focus.update", strconv.FormatBool(wasUpdating)) }()

	dir := t.TempDir()
	value := buildEnvelope(t, 100)
	for name, opts := range map[string][]golden.Opt{
		"wrapped":  {golden.WithDir(dir), golden.WithFormat(golden.YAML), golden.WithYAMLWrap(76)},
		"one-line": {golden.WithDir(dir), golden.WithFormat(golden.YAML)},
	} {
		tb := focustest.New()
		if !golden.New(tb, opts...).Assert(name, value) {
			t.Fatalf("%s: recording failed: %s", name, tb.Output())
		}
	}

	wrapped, err := os.ReadFile(filepath.Join(dir, "wrapped.golden.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wrapped), "\nxdr: |-\n  ") {
		t.Fatalf("wrapped fixture has no xdr block scalar:\n%s", wrapped)
	}
	for _, line := range strings.Split(string(wrapped), "\n") {
		if strings.HasPrefix(line, "  ") && !strings.Contains(line, ":") && len(line) > 2+76 {
			t.Errorf("xdr line is %d columns, want at most 78: %q", len(line), line)
		}
	}
	oneLine, err := os.ReadFile(filepath.Join(dir, "one-line.golden.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(oneLine), "xdr: |") {
		t.Fatalf("default YAML wrapped the payload:\n%s", oneLine)
	}

	// Both read back as the same fixture, and compare equal to the value.
	a, errA := golden.Load(filepath.Join(dir, "wrapped.golden.yaml"))
	b, errB := golden.Load(filepath.Join(dir, "one-line.golden.yaml"))
	if errA != nil || errB != nil || a.XDR != b.XDR {
		t.Fatalf("wrapped and one-line fixtures differ: %v, %v", errA, errB)
	}
	if err := flag.Set("focus.update", "false"); err != nil {
		t.Fatal(err)
	}
	tb := focustest.New()
	if !golden.New(tb, golden.WithDir(dir), golden.WithFormat(golden.YAML)).Assert("wrapped", value) {
		t.Fatalf("wrapped fixture does not compare equal: %s", tb.Output())
	}
}
