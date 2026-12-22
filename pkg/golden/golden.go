// Package golden provides golden-file testing for Stellar XDR.
//
// Golden files here are readable JSON rather than opaque blobs. A fixture
// stores the base64 XDR as the source of truth alongside its decoded form, so
// when a golden file changes, the pull-request diff shows which field changed
// rather than one unreadable string being replaced by another. That is the
// whole point: a golden test nobody can review is a golden test nobody
// updates carefully.
//
// Files are rewritten by running the test suite with -focus.update:
//
//	go test ./... -focus.update
//
// The flag is namespaced so it never collides with a project's own -update.
//
// Fixtures may be stored compressed — a .golden.json.gz or .golden.json.zst
// suffix writes them that way — and reads are transparent about it; content is
// compared after line-ending normalization, so a checkout on Windows asserts
// the same as one on Linux.
//
// Fixtures support dynamic template interpolation via Go templates. When variables
// are supplied via WithVariables or passed into evaluation contexts, template tokens
// such as {{add .SeqNum 1}}, {{sub .SeqNum 1}}, and {{timeOffset "-1h"}} are evaluated.
package golden

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
	lensformat "github.com/stellar-optics/stellar-xdr-lens/pkg/lens/format"
	"github.com/stellar/go-stellar-sdk/network"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

// streamThreshold is the fixture size in bytes above which Assert switches
// from the in-memory diff to the streaming diff implemented in stream_diff.go.
// 1 MB matches the requirement from issue #349.
const streamThreshold = 1 << 20 // 1 MiB

// updateFlag is registered on the default command line so any test binary
// importing this package accepts -focus.update.
var updateFlag = flag.Bool("focus.update", false,
	"rewrite stellar-focus golden files instead of comparing against them")

// pruneIgnoresFlag is registered on the default command line so any test binary
// importing this package accepts -focus.prune-ignores.
var pruneIgnoresFlag = flag.Bool("focus.prune-ignores", false,
	"evaluate and warn about unused ignore rules in golden fixtures")

// Update reports whether the suite was run with -focus.update.
//
// Tests rarely need this directly — Assert already honours the flag — but it
// is exported for suites that generate fixtures in some other way and want to
// follow the same convention.
func Update() bool { return *updateFlag }

// PruneIgnores reports whether the suite was run with -focus.prune-ignores.
func PruneIgnores() bool { return *pruneIgnoresFlag }

// FormatVersion identifies the golden file layout, so a future change can be
// detected rather than silently misread.
const FormatVersion = "focus/v1"

// Fixture is the on-disk form of a golden file.
//
// Field order in the struct is the order in the file, chosen so a diff shows
// the identifying information first and the large decoded tree last.
type Fixture struct {
	// Format identifies the layout version.
	Format string `json:"format"`
	// Type is the XDR type, e.g. "TransactionEnvelope".
	Type string `json:"type"`
	// Description is a free-text note explaining what this fixture is for.
	Description string `json:"description,omitempty"`
	// XDR is the base64 payload and the source of truth for comparisons.
	XDR string `json:"xdr"`
	// Captured records where the fixture came from, when it was captured
	// from a live network rather than written by hand.
	Captured *Provenance `json:"captured,omitempty"`
	// Rendered records the focus and lens versions that produced the decoded
	// section. It is metadata for reviewers and is ignored for comparison.
	Rendered *RenderedVersions `json:"rendered,omitempty"`
	// Decoded is the human-readable form, present so a reviewer can see in a
	// pull request what actually changed. It is never used for comparison.
	Decoded json.RawMessage `json:"decoded,omitempty"`
}

// RenderedVersions names the decoder versions that wrote the decoded section.
type RenderedVersions struct {
	Focus string `json:"focus,omitempty"`
	Lens  string `json:"lens,omitempty"`
}

// Provenance records where a captured fixture came from, so a stale fixture
// can be traced and re-verified.
//
// NetworkPassphrase is recorded alongside the network name because the name
// alone is ambiguous: a transaction hash and its signatures are bound to the
// passphrase, and two private networks can share a name but not a
// passphrase.
type Provenance struct {
	Network           string `json:"network"`
	NetworkPassphrase string `json:"networkPassphrase,omitempty"`
	Ledger            uint32 `json:"ledger,omitempty"`
	Protocol          uint32 `json:"protocol,omitempty"`
	TxHash            string `json:"txHash,omitempty"`
	At                string `json:"at"`
	Endpoint          string `json:"endpoint,omitempty"`
	Anonymized        bool   `json:"anonymized,omitempty"`
	// SignaturesMasked marks a fixture whose signature bytes were replaced
	// with filler by anonymization: they verify against no key, so an
	// assertion that checks a signature cryptographically fails on it.
	SignaturesMasked bool `json:"signaturesMasked,omitempty"`
	Sanitized        bool `json:"sanitized,omitempty"`
	// LedgerKey is the base64 LedgerKey a ledger-entry fixture was captured
	// by, so verify can fetch the entry again.
	LedgerKey string `json:"ledgerKey,omitempty"`
	// LiveUntilLedger is the entry's TTL when it was captured: the last
	// ledger a contract data or code entry is live in. verify reports a
	// change as drift.
	LiveUntilLedger uint32 `json:"liveUntilLedger,omitempty"`
	// Mutated marks a negative fixture written by focus mutate: its XDR was
	// deliberately corrupted, so it no longer matches anything on the chain
	// and verify skips it.
	Mutated bool `json:"mutated,omitempty"`
}

// Passphrase returns the passphrase of the network the fixture was captured
// from, ready for focus.WithNetworkPassphrase.
//
// A fixture recorded before passphrases were, or one whose source did not
// report it, falls back to the passphrase of the network it names when that
// is a known public one. The result is empty when neither says, as for a
// hand-written fixture.
func (f *Fixture) Passphrase() string {
	if f == nil || f.Captured == nil {
		return ""
	}
	if f.Captured.NetworkPassphrase != "" {
		return f.Captured.NetworkPassphrase
	}
	return PassphraseFor(f.Captured.Network)
}

// Golden compares values against golden files on disk.
type Golden struct {
	t                focus.TB
	dir              string
	suffix           string
	format           Format
	opts             []focus.Option
	trackedRules     []*TrackedIgnoreRule
	trackedMu        sync.Mutex
	noiseSuppression bool
	desc             string
	typeHnt          string
	vars             any
	// diffContext is how many unchanged sibling fields a failure diff shows
	// around each difference. nil means the focus default.
	diffContext *int
	// normalizers run over the decoded value tree before it is compared or
	// written to a golden file. See WithCustomNormalizer.
	normalizers []NormalizerFunc
	// yamlWrap wraps a long xdr payload in YAML fixtures. See WithYAMLWrap.
	yamlWrap    int
	rewrittenMu sync.Mutex
	rewritten   []string
	cleanupOnce sync.Once
	// autoCompressThreshold is the size in bytes above which fixtures are
	// automatically compressed. 0 means off.
	autoCompressThreshold int
	// autoCompressCodec is the codec used for auto-compression.
	autoCompressCodec AutoCompressCodec
}

// Opt configures a Golden.
type Opt func(*Golden)

// WithDir sets the directory holding golden files. The default is "testdata".
func WithDir(dir string) Opt {
	return func(g *Golden) { g.dir = dir }
}

// WithSuffix sets the file suffix. The default follows the format, so it is
// ".golden.json" unless WithFormat says otherwise.
func WithSuffix(s string) Opt {
	return func(g *Golden) { g.suffix = s }
}

// WithFormat stores fixtures in the named format instead of JSON, and moves the
// default suffix with it — ".golden.yaml" for YAML and ".golden.txt" for text —
// so a name needs no extension. A WithSuffix given after it still wins.
func WithFormat(f Format) Opt {
	return func(g *Golden) {
		g.format = f
		g.suffix = f.DefaultSuffix()
	}
}

// WithOptions applies focus assertion options — ignore and normalize rules —
// to every comparison this Golden makes.
func WithOptions(opts ...focus.Option) Opt {
	return func(g *Golden) { g.opts = append(g.opts, opts...) }
}

// WithDiffContext sets how many unchanged sibling fields a golden mismatch
// shows around each changed field. The default is three; zero disables the
// surrounding context and shows only the differences themselves.
//
// A large fixture that differs by one field should not bury that field in
// hundreds of lines of unchanged output, so the context is trimmed around the
// difference and any omitted fields are noted in the message.
func WithDiffContext(lines int) Opt {
	return func(g *Golden) {
		n := max(lines, 0)
		g.diffContext = &n
	}
}

// WithNoiseSuppression controls automatic normalization of volatile XDR fields.
// It is enabled by default; disable it when a test intentionally checks them.
func WithNoiseSuppression(enabled bool) Opt {
	return func(g *Golden) { g.noiseSuppression = enabled }
}

// WithDescription sets the description written into new golden files.
func WithDescription(d string) Opt {
	return func(g *Golden) { g.desc = d }
}

// WithType forces the XDR type rather than detecting it, which is worth doing
// for short payloads where detection is ambiguous.
func WithType(typeName string) Opt {
	return func(g *Golden) { g.typeHnt = typeName }
}

// WithVariables supplies data used to interpolate templates in loaded fixtures.
func WithVariables(variables any) Opt {
	return func(g *Golden) { g.vars = variables }
}

// New returns a Golden bound to a test.
func New(t focus.TB, opts ...Opt) *Golden {
	g := &Golden{
		t: t, dir: "testdata", suffix: JSON.DefaultSuffix(), format: JSON,
		noiseSuppression: true,
	}
	for _, o := range opts {
		o(g)
	}
	return g
}

// Path returns the file a given name maps to.
//
// The name is validated before the path is formed: traversal sequences,
// absolute paths and Windows reserved names are rejected rather than joined.
func (g *Golden) Path(name string) (string, error) {
	if err := focus.ValidatePathName(name); err != nil {
		return "", fmt.Errorf("golden: invalid name %q: %w", name, err)
	}
	if !strings.HasSuffix(name, g.suffix) {
		name += g.suffix
	}
	path, err := focus.SafeJoin(g.dir, name)
	if err != nil {
		return "", fmt.Errorf("golden: invalid name %q: %w", name, err)
	}
	return path, nil
}

// Assert compares a value against the named golden file.
//
// With -focus.update the file is written instead, and the assertion passes.
// A missing file is reported with the command to create it rather than as a
// bare "no such file" — the first run of a new golden test should tell you
// what to do next.
func (g *Golden) Assert(name string, actual focus.Value) bool {
	g.t.Helper()
	return g.assert(g.t, name, actual, "", nil)
}

// Require compares a value against the named golden file and stops the test
// when it does not match.
//
// It is the fatal counterpart of Assert, for the tests where everything
// after the comparison would be meaningless: a fixture that does not exist,
// a decode that failed, a transaction that was never built.
//
// The diagnostic is the one Assert reports — the same diff, in the same
// layout, with the same -focus.update instructions — but it is delivered as
// a single fatal message, so a test that stops still shows the reader
// everything a test that continued would have shown.
func (g *Golden) Require(name string, actual focus.Value) bool {
	g.t.Helper()

	// The comparison reports through a TB, and the report has to survive
	// the failure, so the messages are collected and delivered together.
	buffer := &messageBuffer{TB: g.t}
	ok := g.assert(buffer, name, actual, "", nil)
	if !ok {
		g.t.Fatalf("%s", buffer.text())
	}
	return ok
}

// assert compares a value against the named golden file, reporting through
// tb.
//
// description and extra are supplied by AssertAll: a plain Assert writes the
// suite's description into a new fixture and uses the suite's options only.
func (g *Golden) assert(
	tb focus.TB,
	name string,
	actual focus.Value,
	description string,
	extra []focus.Option,
) bool {
	g.t.Helper()
	tb.Helper()
	path, err := g.Path(name)
	if err != nil {
		tb.Errorf("%v", err)
		return false
	}

	if Update() && focus.UpdateRunMatches(name, path) {
		if err := g.write(path, actual, description); err != nil {
			tb.Errorf("golden: updating %s: %v", path, err)
			return false
		}
		g.recordRewritten(path)
		return true
	}

	want, err := LoadAs(path, g.format)
	if errors.Is(err, os.ErrNotExist) {
		// A compressed twin counts: a repository that compressed its fixtures
		// should not have to reconfigure every assertion to keep passing.
		for _, suffix := range compressedTwinSuffixes {
			if twin, twinErr := LoadAs(path+suffix, g.format); twinErr == nil {
				path, want, err = path+suffix, twin, nil
				break
			}
		}
	}
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			tb.Errorf("golden: %s does not exist yet.\n"+
				"Create it by running:\n\n    %s\n", path, specificUpdateCommand(name))
			return false
		}
		tb.Errorf("golden: reading %s: %v", path, err)
		return false
	}
	if g.vars != nil {
		want, err = InterpolateFixture(want, g.vars)
		if err != nil {
			tb.Errorf("golden: interpolating %s: %v", path, err)
			return false
		}
	}

	typeName := g.typeHnt
	if typeName == "" {
		typeName = want.Type
	}

	// A custom normalizer redacts or transforms parts of the decoded tree
	// (an ephemeral salt, a user id) that should never be XDR-equal across
	// runs, so the comparison itself has to move onto the normalized
	// decoded tree instead of the raw XDR for this call.
	if len(g.normalizers) > 0 {
		return g.assertNormalized(tb, path, want, actual, typeName)
	}
	if g.hasTrackedRules() {
		g.checkTrackedRules(typeName, want.XDR, actual)
	}

	// The comparison is against the stored XDR, never the decoded rendering:
	// the decoded form exists for humans reading diffs, and treating it as
	// authoritative would make the assertion depend on lens's formatting.
	ok := focus.AssertEqualAs(tb, typeName, want.XDR, actual, g.options(extra)...)
	if !ok {
		tb.Errorf("golden: %s is out of date.\n"+
			"If the change above is intended, re-record it with:\n\n    %s\n", path, specificUpdateCommand(name))

		// For large fixtures, also emit a streaming diff so the terminal
		// does not have to hold two full copies of the fixture in memory.
		g.maybeStreamDiff(tb, path, want.XDR, actual, typeName)
	}

	if PruneIgnores() && g.hasTrackedRules() {
		g.trackedMu.Lock()
		stale := DetectStaleRules(g.trackedRules)
		g.trackedMu.Unlock()
		for _, r := range stale {
			g.logf("%s", FormatStaleRuleWarning(r.Pattern, r.Location))
		}
		if Update() && len(stale) > 0 {
			g.logf("%s", PruneReport(stale))
		}
	}

	return ok
}

// assertNormalized compares want and actual on their normalized decoded
// trees rather than on XDR equality, for a Golden configured with one or
// more WithCustomNormalizer options. See normalize.go.
func (g *Golden) assertNormalized(tb focus.TB, path string, want *Fixture, actual focus.Value, typeName string) bool {
	g.t.Helper()
	tb.Helper()

	var wantTree any
	if err := json.Unmarshal(want.Decoded, &wantTree); err != nil {
		tb.Errorf("golden: decoding stored fixture %s for custom normalization: %v", path, err)
		return false
	}
	gotFixture, err := Build(actual, typeName, "", nil)
	if err != nil {
		tb.Errorf("golden: encoding actual value for custom normalization: %v", err)
		return false
	}
	var gotTree any
	if err := json.Unmarshal(gotFixture.Decoded, &gotTree); err != nil {
		tb.Errorf("golden: decoding actual value for custom normalization: %v", err)
		return false
	}

	wantTree = applyNormalizers("", wantTree, g.normalizers)
	gotTree = applyNormalizers("", gotTree, g.normalizers)

	wantJSON, err := json.MarshalIndent(wantTree, "", "  ")
	if err != nil {
		tb.Errorf("golden: rendering normalized fixture %s: %v", path, err)
		return false
	}
	gotJSON, err := json.MarshalIndent(gotTree, "", "  ")
	if err != nil {
		tb.Errorf("golden: rendering normalized actual value: %v", err)
		return false
	}
	if bytes.Equal(wantJSON, gotJSON) {
		return true
	}

	tb.Errorf("golden: %s is out of date after custom normalization.\n"+
		"want:\n%s\n\ngot:\n%s\n\n"+
		"If the change above is intended, re-record it with:\n\n    %s\n",
		path, wantJSON, gotJSON, specificUpdateCommand(strings.TrimSuffix(filepath.Base(path), filepath.Ext(path))))
	return false
}

func (g *Golden) trackIgnoreRule(pattern, location string) {
	g.trackedMu.Lock()
	defer g.trackedMu.Unlock()
	g.trackedRules = append(g.trackedRules, &TrackedIgnoreRule{
		Pattern:  pattern,
		Location: location,
		Hits:     0,
	})
}

func (g *Golden) hasTrackedRules() bool {
	g.trackedMu.Lock()
	defer g.trackedMu.Unlock()
	return len(g.trackedRules) > 0
}

// TrackedRules returns the ignore rules tracked by this Golden instance.
func (g *Golden) TrackedRules() []*TrackedIgnoreRule {
	g.trackedMu.Lock()
	defer g.trackedMu.Unlock()
	rules := make([]*TrackedIgnoreRule, len(g.trackedRules))
	for i, r := range g.trackedRules {
		clone := *r
		rules[i] = &clone
	}
	return rules
}

// checkTrackedRules evaluates differences between stored and fresh payloads and counts rule hits.
func (g *Golden) checkTrackedRules(typeName, wantXDR string, actual focus.Value) {
	stored, err1 := lens.DecodeAs(wantXDR, typeName)
	encodedActual, _, encErr := focus.Encode(actual, typeName)
	if encErr != nil {
		return
	}
	fresh, err2 := lens.DecodeAs(encodedActual, typeName)
	if err1 != nil || err2 != nil {
		return
	}
	diff, err := lens.Diff(stored, fresh)
	if err != nil || len(diff.Changes) == 0 {
		return
	}
	g.trackedMu.Lock()
	defer g.trackedMu.Unlock()
	for _, ch := range diff.Changes {
		for _, r := range g.trackedRules {
			if focus.MatchPath(r.Pattern, ch.Path) {
				r.Hits++
			}
		}
	}
}

// maybeStreamDiff emits a streaming diff when the serialized fixture exceeds
// streamThreshold bytes. It is a best-effort hint: errors are logged but do
// not cause the test to fail twice.
func (g *Golden) maybeStreamDiff(tb focus.TB, path, wantXDR string, actual focus.Value, typeName string) {
	ser := SerializerForPath(path)
	var r1 io.Reader

	if fi, err := os.Stat(path); err == nil && fi.Size() >= streamThreshold {
		f1, err := os.Open(path)
		if err == nil {
			defer f1.Close()
			if zr, closeFn, zErr := decompressingReader(path, f1); zErr == nil {
				defer closeFn()
				r1 = zr
			}
		}
	}

	if r1 == nil {
		wantFixture := &Fixture{Format: FormatVersion, Type: typeName, XDR: wantXDR}
		wantBytes, err := ser.Marshal(wantFixture)
		if err != nil || len(wantBytes) < streamThreshold {
			return
		}
		r1 = bytes.NewReader(wantBytes)
	}

	gotFixture, err := Build(actual, typeName, "", nil)
	if err != nil {
		return
	}
	gotBytes, err := ser.Marshal(gotFixture)
	if err != nil {
		return
	}

	var out bytes.Buffer
	differed, err := StreamDiff(r1, bytes.NewReader(gotBytes), &out, DefaultMaxStreamDifferences)
	if err != nil || !differed {
		return
	}
	tb.Errorf("golden: streaming diff for %s (fixture >1 MB):\n%s", path, out.String())
}

// options merges the suite's assertion options with a case's own.
//
// The case's options come last, so a case can add to what the suite already
// asks for. focus options accumulate rather than replace one another, so
// nothing is overridden by the order; the order is only about reading.
func (g *Golden) options(extra []focus.Option) []focus.Option {
	opts := make([]focus.Option, 0, len(g.opts)+len(extra)+1)
	if g.noiseSuppression {
		opts = append(opts, noiseSuppressionOptions()...)
	}
	opts = append(opts, g.opts...)
	opts = append(opts, extra...)
	if g.diffContext != nil {
		opts = append(opts, focus.WithDiffContext(*g.diffContext))
	}
	return opts
}

// messageBuffer collects the messages an assertion reports instead of
// reporting them.
//
// It exists so that a fatal assertion can deliver its whole diagnostic as
// one message. The diff and the command that re-records the fixture have to
// reach the reader together: a reader who gets only the diff does not know
// what to do about it, and a reader who gets only the remedy does not know
// what changed.
type messageBuffer struct {
	focus.TB
	messages []string
}

// Errorf records the message rather than reporting it.
func (buf *messageBuffer) Errorf(format string, args ...any) {
	buf.messages = append(buf.messages, fmt.Sprintf(format, args...))
}

// Fatalf records the message rather than reporting it.
//
// A comparison never fails fatally, so nothing should reach this; recording
// keeps the whole diagnostic in one place if that ever changes.
func (buf *messageBuffer) Fatalf(format string, args ...any) {
	buf.messages = append(buf.messages, fmt.Sprintf(format, args...))
}

// text returns the collected messages, in the order they were reported and
// with the same layout they would have had on the terminal.
func (buf *messageBuffer) text() string {
	var b strings.Builder
	for _, m := range buf.messages {
		b.WriteString(m)
		if !strings.HasSuffix(m, "\n") {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// write records a value as a golden file.
//
// A description given for one case overrides the suite's own, so a table can
// say what each of its fixtures is for.
//
// If autoCompressThreshold is set and the fixture size exceeds it, the fixture
// is written compressed with the configured codec, and any stale uncompressed
// sibling is deleted.
func (g *Golden) write(path string, actual focus.Value, description string) error {
	if description == "" {
		description = g.desc
	}
	fixture, err := Build(actual, g.typeHnt, description, nil)
	if err != nil {
		return err
	}
	if len(g.normalizers) > 0 {
		var tree any
		if err := json.Unmarshal(fixture.Decoded, &tree); err != nil {
			return fmt.Errorf("normalizing decoded form of %s: %w", path, err)
		}
		tree = applyNormalizers("", tree, g.normalizers)
		normalized, err := json.Marshal(tree)
		if err != nil {
			return fmt.Errorf("normalizing decoded form of %s: %w", path, err)
		}
		fixture.Decoded = normalized
	}
	// A wrapped YAML fixture is marshalled here because SaveAs cannot wrap, and
	// auto-compress needs the bytes to measure them.
	wrap := g.format == YAML && g.yamlWrap > 0
	if wrap || g.autoCompressThreshold > 0 {
		ser, err := SerializerFor(g.format)
		if err != nil {
			return err
		}
		if wrap {
			ser = yamlSerializer{wrap: g.yamlWrap}
		}
		serialized, err := ser.Marshal(fixture)
		if err != nil {
			return fmt.Errorf("marshaling fixture %s: %w", path, err)
		}
		if g.autoCompressThreshold > 0 && len(serialized) > g.autoCompressThreshold {
			compressedPath := compressPath(path, g.autoCompressCodec)
			if err := WriteFile(compressedPath, serialized); err != nil {
				return fmt.Errorf("writing compressed fixture %s: %w", compressedPath, err)
			}
			// Delete stale uncompressed sibling.
			os.Remove(path)
			return nil
		}
		if wrap {
			return WriteFile(path, serialized)
		}
	}
	return SaveAs(path, fixture, g.format)
}

// specificUpdateCommand names a command that rewrites only one fixture.
func specificUpdateCommand(name string) string {
	return fmt.Sprintf("go test ./... -focus.update -focus.update.run='^%s$'", regexp.QuoteMeta(name))
}

// recordRewritten remembers a fixture this Golden rewrote, so a test can
// report the rewritten paths at the end of its run.
func (g *Golden) recordRewritten(path string) {
	g.rewrittenMu.Lock()
	g.rewritten = append(g.rewritten, path)
	g.rewrittenMu.Unlock()
	if c, ok := g.t.(interface{ Cleanup(func()) }); ok {
		g.cleanupOnce.Do(func() {
			c.Cleanup(func() {
				for _, p := range g.Rewritten() {
					fmt.Fprintf(os.Stderr, "golden: rewrote %s\n", p)
				}
			})
		})
	}
}

// Rewritten returns the fixtures this Golden has rewritten, in order.
func (g *Golden) Rewritten() []string {
	g.rewrittenMu.Lock()
	defer g.rewrittenMu.Unlock()
	out := make([]string, len(g.rewritten))
	copy(out, g.rewritten)
	return out
}

// renderedVersions reports the focus and lens versions available to this
// binary, for the fixture's rendered metadata block.
func renderedVersions() *RenderedVersions {
	r := &RenderedVersions{Focus: "dev", Lens: "unknown"}
	if info, ok := debug.ReadBuildInfo(); ok && info != nil {
		if strings.HasSuffix(info.Main.Path, "/stellar-focus") && info.Main.Version != "" && info.Main.Version != "(devel)" {
			r.Focus = info.Main.Version
		}
		for _, dep := range info.Deps {
			if strings.Contains(dep.Path, "stellar-xdr-lens") && dep.Version != "" {
				r.Lens = dep.Version
			}
		}
	}
	return r
}

// Case is one entry of a table-driven golden test.
//
// See docs/guides/table_driven_golden.md for table construction and runner
// behavior.
//
// The description and the options travel with the entry rather than with the
// suite, so a failure can say which entry failed and what it was for — the
// context a list of bare names cannot carry.
type Case struct {
	// Name is the golden file's base name, without a suffix.
	Name string
	// Value is the XDR compared against the golden file.
	Value focus.Value
	// Description is a note recorded in the fixture when it is written, and
	// shown beside the entry in the failure summary.
	Description string
	// Options are assertion options for this entry alone, merged over the
	// suite's own options.
	Options []focus.Option
}

// AssertAll compares every case of a table against its golden file.
//
// Every case runs even when an earlier one fails: a table that stops at the
// first failure hides how much of the table is broken. The result is false
// when any case failed.
//
// A failure reports the whole table, so the broken entry can be found without
// scanning filenames:
//
//	golden: table summary — 3 case(s), 1 failed:
//	  [1/3] payment_v1: ok
//	  [2/3] payment_v2: DRIFTED (a payment that moved)
//	  [3/3] payment_v3: ok
//
// and each failure is repeated with the entry's index, name and description
// attached, so the diff that follows says which entry it belongs to.
//
// A case whose fixture the .focusignore file at the fixture root excludes is
// left out of the table entirely, in update mode as well as when comparing: a
// draft that is not ready to be verified should neither fail the suite nor be
// re-recorded by -focus.update.
func (g *Golden) AssertAll(cases []Case) bool {
	g.t.Helper()

	ignores, err := LoadIgnore(g.dir)
	if err != nil {
		g.t.Errorf("golden: %v", err)
		return false
	}
	cases, skipped := g.unignored(cases, ignores)
	if skipped > 0 {
		g.logf("golden: %d of %d case(s) skipped by %s",
			skipped, skipped+len(cases), IgnoreFileName)
	}

	results := make([]caseResult, 0, len(cases))
	failed := 0
	for i, c := range cases {
		result := g.runCase(i+1, c)
		if !result.ok {
			failed++
		}
		results = append(results, result)
	}

	summary := tableSummary(results, failed)
	if failed == 0 {
		g.logf("%s", summary)
		return true
	}

	g.t.Errorf("%s", summary)
	for _, r := range results {
		for _, msg := range r.messages {
			g.t.Errorf("golden: %s failed:\n%s", r.label(len(results)), msg)
		}
	}

	// Print the structured summary table so a reviewer can see at a glance
	// which fixtures failed and which fields changed (issue #346).
	var tableBuf bytes.Buffer
	RenderSummaryTable(&tableBuf, results, failed)
	if tableBuf.Len() > 0 {
		g.t.Errorf("%s", tableBuf.String())
	}

	return false
}

// AssertAllParallel compares every case of a table against its golden file
// in parallel.
//
// When the test value supports subtests, each case runs as a parallel subtest
// so the go test output names it individually. Otherwise each case runs in its
// own goroutine. Either way, results are collected thread-safely and reported
// in table order after every case finishes.
func (g *Golden) AssertAllParallel(cases []Case) bool {
	g.t.Helper()

	ignores, err := LoadIgnore(g.dir)
	if err != nil {
		g.t.Errorf("golden: %v", err)
		return false
	}
	cases, skipped := g.unignored(cases, ignores)
	if skipped > 0 {
		g.logf("golden: %d of %d case(s) skipped by %s",
			skipped, skipped+len(cases), IgnoreFileName)
	}

	collector := newCaseResultCollector(len(cases))
	if runner, ok := g.t.(subtestRunner); ok {
		g.runParallelSubtests(runner, cases, collector)
	} else {
		var wg sync.WaitGroup
		for i, c := range cases {
			wg.Add(1)
			go func(idx int, cs Case) {
				defer wg.Done()
				collector.record(idx, g.runCaseWith(g.t, idx+1, cs))
			}(i, c)
		}
		wg.Wait()
	}
	results, failed := collector.snapshot()

	summary := tableSummary(results, failed)
	if failed == 0 {
		g.logf("%s", summary)
		return true
	}

	g.t.Errorf("%s", summary)
	for _, r := range results {
		for _, msg := range r.messages {
			g.t.Errorf("golden: %s failed:\n%s", r.label(len(results)), msg)
		}
	}

	var tableBuf bytes.Buffer
	RenderSummaryTable(&tableBuf, results, failed)
	if tableBuf.Len() > 0 {
		g.t.Errorf("%s", tableBuf.String())
	}

	return false
}

// unignored drops the cases whose fixture .focusignore excludes, and reports
// how many were dropped.
func (g *Golden) unignored(cases []Case, ignores *Ignore) ([]Case, int) {
	kept := make([]Case, 0, len(cases))
	skipped := 0
	for _, c := range cases {
		if path, err := g.Path(c.Name); err == nil && ignores.Matches(path) {
			skipped++
			continue
		}
		kept = append(kept, c)
	}
	return kept, skipped
}

// runCase runs one case of a table and collects what it reported.
func (g *Golden) runCase(index int, c Case) caseResult {
	g.t.Helper()
	return g.runCaseWith(g.t, index, c)
}

// runCaseWith runs one case reporting through tb, so a parallel subtest can
// collect its own result without sharing the parent test's reporter.
func (g *Golden) runCaseWith(tb focus.TB, index int, c Case) caseResult {
	g.t.Helper()
	tb.Helper()

	rec := &recorder{tb: tb}
	ok := g.assert(rec, c.Name, c.Value, c.Description, c.Options)

	result := caseResult{index: index, name: c.Name, description: c.Description, ok: ok}
	result.messages = append(result.messages, rec.errs...)
	result.messages = append(result.messages, rec.fatals...)
	return result
}

// logf writes to the test log when the TB has one.
//
// focus.TB carries no Logf — Helper, Errorf, Fatalf, Name, Cleanup and
// TempDir — so there is no way to report a passing summary through it
// without failing the test.
// A TB that also offers Logf gets the summary for free; one that does not
// simply does not see it.
func (g *Golden) logf(format string, args ...any) {
	if l, ok := g.t.(interface{ Logf(string, ...any) }); ok {
		l.Logf(format, args...)
	}
}

// caseResult is what one case of a table did.
type caseResult struct {
	// index is the case's position in the table, counting from one.
	index int
	// name is the case's golden file name.
	name string
	// description is the case's note, when it has one.
	description string
	// ok reports whether the case matched its golden file.
	ok bool
	// messages are the failures the case reported.
	messages []string
}

// label names the case in a failure message.
func (r caseResult) label(total int) string {
	label := fmt.Sprintf("[%d/%d] %s", r.index, total, r.name)
	if r.description != "" {
		label += " (" + r.description + ")"
	}
	return label
}

// status is the word the summary table uses for the case.
func (r caseResult) status() string {
	if r.ok {
		return "ok"
	}
	return "DRIFTED"
}

// tableSummary renders the table of cases and how each of them went.
func tableSummary(results []caseResult, failed int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "golden: table summary — %d case(s), %d failed:", len(results), failed)
	for _, r := range results {
		fmt.Fprintf(&b, "\n  [%d/%d] %s: %s", r.index, len(results), r.name, r.status())
		if r.description != "" {
			fmt.Fprintf(&b, " (%s)", r.description)
		}
	}
	return b.String()
}

// recorder captures what an assertion reports, so a table-driven failure can
// be re-emitted with the entry's identity attached to it.
//
// Assertions report through TB.Errorf and have no other channel, so the
// context a table needs — the entry's index, name and description — can only
// be added by intercepting that channel.
type recorder struct {
	tb     focus.TB
	errs   []string
	fatals []string
}

// Helper implements focus.TB.
func (r *recorder) Helper() { r.tb.Helper() }

// Name implements focus.TB.
func (r *recorder) Name() string { return r.tb.Name() }

// Cleanup implements focus.TB, delegating to the wrapped test so teardown
// registered during a table case runs at the real test's end.
func (r *recorder) Cleanup(fn func()) { r.tb.Cleanup(fn) }

// TempDir implements focus.TB, delegating to the wrapped test so the
// directory's lifetime is the test's, not the table case's.
func (r *recorder) TempDir() string { return r.tb.TempDir() }

// Errorf implements focus.TB, recording the message rather than reporting it.
func (r *recorder) Errorf(format string, args ...any) {
	r.errs = append(r.errs, fmt.Sprintf(format, args...))
}

// Fatalf implements focus.TB, recording the message rather than aborting.
//
// The assertions this package uses report through Errorf, so nothing here
// ends a test early; a fatal would be replayed as an ordinary failure.
func (r *recorder) Fatalf(format string, args ...any) {
	r.fatals = append(r.fatals, fmt.Sprintf(format, args...))
}

// Build turns a value into a Fixture, decoding it for the human-readable
// section.
func Build(v focus.Value, typeName, description string, provenance *Provenance) (*Fixture, error) {
	b64, decoded, err := focus.Encode(v, typeName)
	if err != nil {
		return nil, err
	}

	fixture := &Fixture{
		Format:      FormatVersion,
		Type:        decoded.Type,
		Description: description,
		XDR:         b64,
		Captured:    provenance,
		Rendered:    renderedVersions(),
	}

	// The decoded section is lens's own JSON, so it matches what
	// `lens decode --json` prints for the same payload.
	rendered, err := renderDecoded(decoded)
	if err != nil {
		return nil, err
	}
	fixture.Decoded = rendered

	return fixture, nil
}

// renderDecoded renders a decoded value as the JSON tree a fixture stores.
func renderDecoded(decoded *lens.Value) (json.RawMessage, error) {
	var buf bytes.Buffer
	f := lensformat.NewJSONFormatter(lensformat.WithIndent("  "))
	if err := f.Format(&buf, decoded); err != nil {
		return nil, fmt.Errorf("rendering decoded form: %w", err)
	}
	return json.RawMessage(bytes.TrimSpace(buf.Bytes())), nil
}

// Refresh re-renders the decoded section of a fixture from the XDR it stores.
//
// The XDR is the source of truth and the decoded tree beside it is what a
// human reads in a pull request. When the formatter improves, or the
// protocol gains a field, that tree goes stale — and re-recording the
// fixtures to fix it would re-record the data too. Refresh touches only the
// decoded section: the format, the type, the description, the XDR and the
// capture provenance keep their values.
//
// It reports whether the file on disk changed. A fixture whose decoded
// section is already current is left alone, so the command is safe to run
// over a whole testdata directory.
func Refresh(path string) (bool, error) {
	format := FormatForPath(path)

	fixture, err := LoadAs(path, format)
	if err != nil {
		return false, err
	}

	decoded, err := RefreshedDecoded(fixture)
	if err != nil {
		return false, err
	}

	refreshed := *fixture
	refreshed.Decoded = decoded
	refreshed.Rendered = renderedVersions()

	serializer, err := SerializerFor(format)
	if err != nil {
		return false, err
	}
	data, err := serializer.Marshal(&refreshed)
	if err != nil {
		return false, fmt.Errorf("rendering %s: %w", path, err)
	}

	// A compressed fixture is compared by its decompressed content and
	// written back through WriteFile, so refreshing does not silently
	// replace a .gz or .zst fixture with plain bytes.
	current, err := storedBytes(path)
	if err != nil {
		return false, err
	}
	if bytes.Equal(current, data) {
		return false, nil
	}

	if err := WriteFile(path, data); err != nil {
		return false, fmt.Errorf("writing %s: %w", path, err)
	}
	return true, nil
}

// RefreshedDecoded returns the decoded section a fixture would carry after a
// refresh, without writing anything.
//
// It is what a dry run shows: the tree the fixture would have, next to the
// one it has.
func RefreshedDecoded(f *Fixture) (json.RawMessage, error) {
	if f == nil {
		return nil, errors.New("fixture is nil")
	}
	if f.Type == "" {
		return nil, errors.New("fixture has no type, so there is nothing to decode")
	}
	if strings.TrimSpace(f.XDR) == "" {
		return nil, errors.New("fixture has no XDR, so there is nothing to decode")
	}

	decoded, err := lens.DecodeAs(f.XDR, f.Type)
	if err != nil {
		return nil, fmt.Errorf("decoding %s: %w", f.Type, err)
	}
	return renderDecoded(decoded)
}

// Load reads a golden file, choosing the format from its extension. An
// unrecognised extension is read as JSON, which is what every fixture written
// before the other formats existed is.
func Load(path string) (*Fixture, error) {
	raw, err := ReadFile(path)
	if err != nil {
		return nil, err
	}
	format := FormatForPath(path)
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		format = JSON
	}
	serializer, err := SerializerFor(format)
	if err != nil {
		return nil, err
	}
	f, err := serializer.Unmarshal(raw)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if err := checkLoadedFormatVersion(path, f); err != nil {
		return nil, err
	}
	return f, nil
}

// LoadAs reads a golden file in an explicit format.
func LoadAs(path string, format Format) (*Fixture, error) {
	// The format is checked before the file is, so an unknown format is
	// reported as such even when the path does not exist.
	serializer, err := SerializerFor(format)
	if err != nil {
		return nil, err
	}

	raw, err := ReadFile(path)
	if err != nil {
		return nil, err
	}
	f, err := serializer.Unmarshal(raw)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	if err := checkLoadedFormatVersion(path, f); err != nil {
		return nil, err
	}
	return f, nil
}

// checkLoadedFormatVersion enforces the format versioning policy for a
// freshly-loaded fixture: reject a format too old to read, and log a warning
// for one accepted only because it falls in the N-1 compatibility window. See
// versioning.go for the policy itself.
func checkLoadedFormatVersion(path string, f *Fixture) error {
	if f == nil {
		return nil
	}
	if err := CheckFormatVersion(f.Format); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if warning := FormatVersionWarning(f.Format); warning != "" {
		log.Printf("golden: %s: %s", path, warning)
	}
	return nil
}

// LoadAll reads every document in a fixture file. A single-document file
// returns one fixture; a multi-document YAML stream returns each document in
// order. Load remains the single-document entry point and rejects multiple
// documents with a message pointing here.
func LoadAll(path string) ([]*Fixture, error) {
	raw, err := ReadFile(path)
	if err != nil {
		return nil, err
	}
	format := FormatForPath(path)
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		format = JSON
	}
	serializer, err := SerializerFor(format)
	if err != nil {
		return nil, err
	}
	if multi, ok := serializer.(interface {
		UnmarshalAll([]byte) ([]*Fixture, error)
	}); ok {
		fixtures, err := multi.UnmarshalAll(raw)
		if err != nil {
			return nil, fmt.Errorf("parsing %s: %w", path, err)
		}
		return fixtures, nil
	}
	f, err := serializer.Unmarshal(raw)
	if err != nil {
		return nil, fmt.Errorf("parsing %s: %w", path, err)
	}
	return []*Fixture{f}, nil
}

// Save writes a golden file, choosing the format from its extension and
// creating the directory if needed.
func Save(path string, f *Fixture) error {
	return SaveAs(path, f, FormatForPath(path))
}

// SaveAs writes a golden file in an explicit format, creating the directory if
// needed.
//
// Output is indented and newline-terminated so that a diff is line-oriented
// and reviewable, which is the reason this format exists at all.
func SaveAs(path string, f *Fixture, format Format) error {
	serializer, err := SerializerFor(format)
	if err != nil {
		return err
	}
	data, err := serializer.Marshal(f)
	if err != nil {
		return err
	}
	return WriteFile(path, data)
}

// knownPassphrases maps the network names a capture records to the
// passphrase those networks sign with.
//
// Only public networks are listed. A standalone or private network has a
// passphrase of its own, which the capture source reports or the caller
// supplies.
var knownPassphrases = map[string]string{
	"testnet":   network.TestNetworkPassphrase,
	"mainnet":   network.PublicNetworkPassphrase,
	"futurenet": network.FutureNetworkPassphrase,
	// stellar/quickstart's standalone network. A fixture captured from it is
	// ephemeral: tx hashes and ledgers differ in every fresh container.
	"local": "Standalone Network ; February 2017",
}

// KnownPassphrasesMap returns a copy of the network-name-to-passphrase map.
// It is safe to call and read concurrently; mutating the returned map has
// no effect on package behavior.
func KnownPassphrasesMap() map[string]string {
	out := make(map[string]string, len(knownPassphrases))
	for k, v := range knownPassphrases {
		out[k] = v
	}
	return out
}

// KnownPassphrases is KnownPassphrasesMap as a package-level variable.
//
// Deprecated: this exported map was read directly by concurrent code with
// no synchronization, and nothing stopped a caller from mutating it and
// racing or silently changing passphrase detection for every other caller.
// Use KnownPassphrasesMap, which returns a defensive copy, or PassphraseFor,
// instead. This alias is retained for one release and will be removed
// afterward.
var KnownPassphrases = KnownPassphrasesMap()

// PassphraseFor returns the passphrase of a known network, or an empty
// string for a network it does not recognise.
func PassphraseFor(networkName string) string {
	return knownPassphrases[networkName]
}

// NewProvenance records a capture at the given time.
//
// The network passphrase is filled in when the network is one of
// KnownPassphrases; for any other network it is left empty for the caller to
// set from the source or from an explicit value.
func NewProvenance(networkName, endpoint string, ledger uint32, txHash string, at time.Time) *Provenance {
	return &Provenance{
		Network:           networkName,
		NetworkPassphrase: PassphraseFor(networkName),
		Ledger:            ledger,
		TxHash:            txHash,
		At:                at.UTC().Format(time.RFC3339),
		Endpoint:          endpoint,
	}
}

// Value loads the fixture at path and returns its payload as an assertion
// input, failing the test when it cannot.
//
// It is the one-liner between a captured fixture file and an assertion:
//
//	meta := golden.Value(t, "testdata/restore.meta.golden.json")
//	focus.AssertEventEmitted(t, meta, want)
//
// Every format Load reads works — JSON, YAML, text, TOML, compact — gzipped
// or zstd-compressed or not. The payload is decoded as the type the fixture
// records, and returned as a *lens.Value, so an assertion never has to guess
// the type of a short or ambiguous payload. An unreadable file, or an XDR
// that does not decode as its recorded type, fails the test with t.Fatalf
// naming the path.
func Value(t focus.TB, path string) focus.Value {
	t.Helper()
	f, err := Load(path)
	if err != nil {
		t.Fatalf("golden.Value: loading %s: %v", path, err)
		return nil
	}
	decoded, err := decodeFixture(f)
	if err != nil {
		t.Fatalf("golden.Value: %s: %v", path, err)
		return nil
	}
	return decoded
}

// Fixtures loads every fixture under dir whose file name matches glob, and
// returns each payload keyed by its name: the path relative to dir, with
// forward slashes and without the golden and compression suffixes.
//
// It is for table tests over a directory of captures:
//
//	for name, meta := range golden.Fixtures(t, "testdata", "*.meta.golden.json") {
//		t.Run(name, func(t *testing.T) { focus.AssertSuccess(t, meta) })
//	}
//
// glob is matched against the file name alone, with filepath.Match; an
// empty glob matches every fixture. Payloads are decoded as Value decodes
// them. A malformed glob, an unreadable fixture, or a directory with no
// matching fixture fails the test: an empty table would pass without
// checking anything.
func Fixtures(t focus.TB, dir, glob string) map[string]focus.Value {
	t.Helper()
	if glob != "" {
		if _, err := filepath.Match(glob, ""); err != nil {
			t.Fatalf("golden.Fixtures: pattern %q: %v", glob, err)
			return nil
		}
	}

	out := map[string]focus.Value{}
	err := filepath.WalkDir(dir, func(path string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() || !isFixtureFile(entry.Name()) {
			return nil
		}
		if glob != "" {
			// The pattern was checked before the walk, so Match cannot fail.
			if ok, err := filepath.Match(glob, entry.Name()); err != nil || !ok {
				return nil //nolint:nilerr // a malformed pattern was rejected above
			}
		}
		f, err := Load(path)
		if err != nil {
			return fmt.Errorf("loading %s: %w", path, err)
		}
		decoded, err := decodeFixture(f)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		out[fixtureName(filepath.ToSlash(rel))] = decoded
		return nil
	})
	if err != nil {
		t.Fatalf("golden.Fixtures: %v", err)
		return nil
	}
	if len(out) == 0 {
		t.Fatalf("golden.Fixtures: no fixture in %s matches %q", dir, glob)
		return nil
	}
	return out
}

// decodeFixture decodes a fixture's payload as the type it records.
func decodeFixture(f *Fixture) (*lens.Value, error) {
	if f.Type == "" {
		return nil, fmt.Errorf("fixture records no XDR type")
	}
	decoded, err := lens.DecodeAs(f.XDR, f.Type)
	if err != nil {
		return nil, fmt.Errorf("decoding the payload as a %s: %w", f.Type, err)
	}
	return decoded, nil
}

// fixtureSuffixes are the file name endings of every fixture format, longest
// first so a compact name is not read as plain JSON.
var fixtureSuffixes = []string{
	".min.json", ".compact.json",
	JSON.DefaultSuffix(), YAML.DefaultSuffix(), Text.DefaultSuffix(), TOML.DefaultSuffix(),
}

// isFixtureFile reports whether name is a fixture file in any format, plain
// or compressed.
func isFixtureFile(name string) bool {
	name = TrimCompressionSuffix(name)
	for _, suffix := range fixtureSuffixes {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}

// fixtureName drops the compression and fixture suffixes from a path.
func fixtureName(path string) string {
	path = TrimCompressionSuffix(path)
	for _, suffix := range fixtureSuffixes {
		if strings.HasSuffix(path, suffix) {
			return strings.TrimSuffix(path, suffix)
		}
	}
	return path
}
