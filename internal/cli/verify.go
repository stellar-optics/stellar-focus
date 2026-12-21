package cli

// The verify command: re-check stored fixtures against the live network.
//
// Split from cli.go so the command that the library exists for — the one
// that tells you a fixture has gone stale — has a file of its own to grow
// in, with its tests beside it.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
	lensformat "github.com/stellar-optics/stellar-xdr-lens/pkg/lens/format"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
	"github.com/stellar-optics/stellar-focus/pkg/simulate"
)

// defaultVerifyDir is what `focus verify` checks when given no paths.
const defaultVerifyDir = "testdata"

// The output formats `focus verify` can produce.
const (
	// formatText prints one line per fixture and a summary, for a human
	// reading a terminal.
	formatText = "text"
	// formatJSON prints a single JSON document, for a script that has to
	// decide what to do about the result.
	formatJSON = "json"
	// formatJUnit prints JUnit XML, for a CI test reporter.
	formatJUnit = "junit"
	// formatTAP prints TAP version 13, for a CI test reporter.
	formatTAP = "tap"
	// formatGitHub prints GitHub Actions workflow commands (::error/::warning).
	formatGitHub = "github"
)

// The statuses a fixture can be reported with in the JSON report.
const (
	// statusMatched means the fixture still matches the chain.
	statusMatched = "matched"
	// statusDrifted means the fixture no longer matches the chain.
	statusDrifted = "drifted"
	// statusSkipped means the fixture could not be checked and was not an
	// error either: it was written by hand, or captured with --sanitize.
	statusSkipped = "skipped"
	// statusErrored means the fixture could not be checked at all.
	statusErrored = "errored"
	// statusFiltered means the run's --since or --filter settings left the
	// fixture out before it was checked.
	statusFiltered = "filtered"
)

// VerifyReport is the machine-readable result of a verification run.
//
// It is what `focus verify --format json` prints: the counts a CI job needs
// to decide whether the run passed, and one entry per fixture so a report
// can name the ones that drifted and say what changed in them.
type VerifyReport struct {
	// Total is the number of fixtures that were considered.
	Total int `json:"total"`
	// Matched is the number that still match the chain.
	Matched int `json:"matched"`
	// Drifted is the number that no longer match the chain.
	Drifted int `json:"drifted"`
	// Skipped is the number that were not checkable and were not errors
	// either: hand-written fixtures, and fixtures captured with --sanitize.
	Skipped int `json:"skipped"`
	// Errored is the number that could not be checked at all.
	Errored int `json:"errored"`
	// Filtered is the number the run's --since or --filter settings left
	// out. A narrowed run reports them so that a run which checked nothing
	// cannot be read as a run that found nothing wrong.
	Filtered int `json:"filtered"`
	// Updated is the number of drifted fixtures --update re-captured and
	// rewrote — or, with --dry-run, would rewrite.
	Updated int `json:"updated,omitempty"`
	// Error explains why the run did not succeed: at least one fixture
	// drifted, or the check could not be completed. It is empty when every
	// fixture that could be checked still matches.
	Error string `json:"error,omitempty"`
	// Results holds one entry per fixture, in the order they were checked.
	Results []VerifyItemResult `json:"results"`
}

// VerifyItemResult is the outcome for one fixture.
type VerifyItemResult struct {
	// Path is the fixture that was checked.
	Path string `json:"path"`
	// Status is one of matched, drifted, skipped or errored.
	Status string `json:"status"`
	// Type is the XDR type the fixture holds.
	Type string `json:"type,omitempty"`
	// Error explains why a fixture was skipped, or why it could not be
	// checked. It is empty for a fixture that matched or drifted.
	Error string `json:"error,omitempty"`
	// DiffCount is the number of differences a drifted fixture has.
	DiffCount int `json:"diff_count,omitempty"`
	// DiffPaths names the fields that changed, in the order lens reports
	// them.
	DiffPaths []string `json:"diff_paths,omitempty"`
	// Updated reports that --update re-captured and rewrote this fixture,
	// or with --dry-run would have.
	Updated bool `json:"updated,omitempty"`
	// UpdateError explains why --update could not rewrite this fixture.
	UpdateError string `json:"update_error,omitempty"`
	// Diffs describes each of those differences: the field, the kind of
	// change, and the value on each side. It is the machine-readable form
	// of the lines the terminal diff prints, so a pipeline can quote what
	// changed without parsing coloured text.
	Diffs []VerifyDiff `json:"diffs,omitempty"`
	// TTLChange says how a ledger entry's live-until ledger moved, as
	// "ttl changed: 1234 -> 5678", when it did. It is drift on its own.
	TTLChange string `json:"ttl_change,omitempty"`
}

// VerifyDiff is one path-level difference inside a drifted fixture.
type VerifyDiff struct {
	// Path locates the field, in the same notation the terminal diff and
	// the failure messages use.
	Path string `json:"path"`
	// Op is the kind of change: modified, added, removed or type_changed.
	Op string `json:"op"`
	// Before is the value the fixture stores. It is null when the field was
	// added, and zero, false and "" are reported as they are.
	Before any `json:"before"`
	// After is the value the chain returned. It is null when the field was
	// removed.
	After any `json:"after"`
}

func newVerifyCmd(cfg *config, stdout, stderr io.Writer) *cobra.Command {
	var format, output string
	var noSummary bool

	cmd := &cobra.Command{
		Use:   "verify [paths...]",
		Short: "Check that stored fixtures still match the chain",
		Long: `Re-fetch each fixture from the network and report any that no longer match.

Only fixtures carrying capture provenance can be checked; hand-written ones,
ones captured with --sanitize, and negative fixtures written by focus mutate
are skipped and reported as such rather than silently passing. Fixtures must have valid provenance (network, ledger, and transaction hash) to be re-fetched from the archive or history.

Paths may be files, directories or patterns. A directory is searched all the
way down, so fixtures kept in subdirectories are checked too; a pattern is
matched like a shell pattern, with "**" standing for any number of
directories. Hidden directories and the paths listed in a .focusignore file
are skipped.

With no path, testdata is checked.

A repository with hundreds of fixtures does not need all of them re-fetched on
every commit, so a run can be narrowed:

  --since <duration|RFC3339>   only check fixtures captured after a threshold
  --filter <pattern>           only check fixtures matching a glob or a
                               metadata selector such as network:testnet.
                               A glob may use / or \ as its separator on any
                               platform, and ** reaches across directories
  --drifted-only               only re-check fixtures that previously drifted
                               or could not be checked
  --include-local              also verify fixtures captured from a local
                               Quickstart network
  --changed-since <ref>         only check fixtures that changed since this
                               git ref (e.g. origin/main, HEAD~5)
  --concurrency <N>, -j <N>    check this many fixtures at once (default 4)

What each run found is cached under .focus, so --drifted-only knows what to
re-check. The cache is a speed-up, never a source of truth.

--changed-since asks git which fixture files differ between the given ref
and the working tree, and checks only those (a rename is checked at its new
path; a deletion needs no check). Outside a git work tree it is not an
error: the run falls back to checking everything --since/--filter would
have checked anyway, with a warning to that effect. An unresolvable ref
inside a git work tree is a usage error, since nothing else can be meant by
it.

With --archive-url, a fixture whose transaction RPC no longer keeps is
checked against the history archive, using the ledger in its provenance.

Fixtures captured from a local Quickstart network are skipped by default with
the reason "captured from an ephemeral local network", because their tx
hashes and ledgers differ in every fresh container. Pass --include-local to
check them anyway.

With --format json, a single JSON document is printed instead of the
human-readable report: the counts, and one entry per fixture, including the
fields that changed and the value on each side of them for a fixture that
drifted. It is meant for a pipeline that has to act on the result — a
pull-request comment, a step summary, a test report — rather than read it.

With --format junit or --format tap, the report is rendered for a CI test
reporter: one test case per fixture, drift reported as a failure, and a
fixture that could not be checked reported as an error. --output writes the
report to a file instead of standard output, so the terminal stays quiet.

With --format github, drifted and errored fixtures are printed as GitHub
Actions workflow commands (::error file=...::message) so they annotate the
pull request. When GITHUB_STEP_SUMMARY is set, a Markdown summary table is
appended to it in every format unless --no-summary is given.

When a drift is legitimate, --update re-captures each drifted fixture from
its provenance and rewrites it in place. The rewrite keeps the fixture's
file format and compression, its description and its network, and masks it
the way the original capture did: an anonymized fixture stays anonymized and
a sanitized one stays sanitized. Under --update, anonymized and sanitized
fixtures are compared with a re-capture masked the same way instead of being
skipped. A fixture with no provenance, or bound to a different network
passphrase from the source, is refused and listed. Each rewrite prints a
unified diff of the fixture's decoded section. --update --dry-run prints the
same and writes nothing. --since, --filter and --drifted-only narrow what
--update touches exactly as they narrow the check.

Exit status is 0 when every checked fixture still matches, 2 when at least one
has drifted, and 1 when a fixture could not be checked at all. The exit
status is the same in every format. A fixture --update rewrote no longer
counts as drifted; under --dry-run it still does.`,
		Example: `  focus verify
  focus verify testdata/ --network mainnet
  focus verify 'testdata/**/*.golden.json'
  focus verify testdata/ --since 48h
  focus verify testdata/ --filter 'envelope*'
  focus verify testdata/ --filter network:testnet
  focus verify testdata/ --drifted-only
  focus verify testdata/ --changed-since origin/main
  focus verify testdata/ --network mainnet \
    --archive-url https://history.stellar.org/prd/core-live/core_live_001
  focus verify testdata/ --format json
  focus verify testdata/ --format junit --output focus-junit.xml
  focus verify testdata/ --format tap --output focus.tap
  focus verify testdata/ --format github
  focus verify testdata/ --no-summary
  focus verify testdata/ --update --dry-run
  focus verify testdata/ --update --filter 'envelope*'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validVerifyFormat(format); err != nil {
				return err
			}
			if output != "" && format == formatText {
				return usageErrorf("--output needs --format json, junit or tap")
			}
			if cfg.updateDryRun() && !cfg.update() {
				return usageErrorf("--dry-run only applies with --update")
			}

			machine := format != formatText
			report, runErr := verifyFixtures(cmd, cfg, stdout, stderr, args, machine)
			return emitVerifyReport(format, output, noSummary, stdout, report, runErr)
		},
	}

	cfg.bindVerifyFlags(cmd)
	cmd.Flags().StringVar(&format, "format", formatText,
		"output format: text, json, junit, tap or github")
	cmd.Flags().StringVar(&output, "output", "",
		"write the report to this file instead of standard output")
	cmd.Flags().BoolVar(&noSummary, "no-summary", false,
		"do not append a Markdown summary to GITHUB_STEP_SUMMARY")

	return cmd
}

// emitVerifyReport renders a report in a machine format, to stdout or to
// output, appends the GitHub step summary unless noSummary is set, and
// returns the run's own error so the exit status is the same in every
// format. The text format was printed as the run went, so it writes no
// report here.
func emitVerifyReport(
	format, output string,
	noSummary bool,
	stdout io.Writer,
	report *VerifyReport,
	runErr error,
) error {
	if format != formatText {
		w := stdout
		if output != "" {
			file, err := os.Create(output)
			if err != nil {
				return failureErrorf("writing %s: %v", output, err)
			}
			defer file.Close()
			w = file
		}

		var writeErr error
		switch format {
		case formatJSON:
			if runErr != nil {
				report.Error = runErr.Error()
			}
			writeErr = writeVerifyReport(w, report)
		case formatJUnit:
			writeErr = writeJUnit(w, report)
		case formatTAP:
			writeErr = writeTAP(w, report)
		case formatGitHub:
			writeErr = writeGitHub(w, report)
		}
		if writeErr != nil {
			return writeErr
		}
	}
	if !noSummary {
		if summaryErr := appendStepSummary(report); summaryErr != nil {
			return failureErrorf("writing the step summary: %v", summaryErr)
		}
	}
	return runErr
}

// validVerifyFormat rejects an output format the command does not have.
//
// It is checked before any work is done, so a typo costs nothing and says
// what the choices are.
func validVerifyFormat(format string) error {
	switch format {
	case formatText, formatJSON, formatJUnit, formatTAP, formatGitHub:
		return nil
	default:
		return usageErrorf("format must be %q, %q, %q, %q or %q, got %q",
			formatText, formatJSON, formatJUnit, formatTAP, formatGitHub, format)
	}
}

// fixtureCheck holds everything a single fixture's check produced: the
// result for the report, and the human rendering buffered so the run can
// print fixtures in path order no matter how many goroutines checked them.
type fixtureCheck struct {
	item    VerifyItemResult
	fixture *golden.Fixture
	line    string
	target  io.Writer
	diff    string
	// counted says whether the fixture was actually looked at: filtered
	// fixtures and ones skipped because their last check matched are not
	// counted, everything else is.
	counted bool
	// recaptured is, under --update, the faithful re-capture of a drifted
	// fixture, ready to be written in its place.
	recaptured *capture.Record
}

// verifyFixtures checks every fixture and reports what it found.
//
// Fixtures are independent of one another, so they are checked with a worker
// pool sized by --concurrency. The report and the terminal output are
// rendered in path order afterwards, so the run's output is stable and
// deterministic whatever the concurrency.
func verifyFixtures(
	cmd *cobra.Command,
	cfg *config,
	stdout, stderr io.Writer,
	args []string,
	machine bool,
) (*VerifyReport, error) {
	report := &VerifyReport{Results: []VerifyItemResult{}}

	// The narrowing settings are read before anything is loaded or fetched,
	// so an unusable one fails before the run has done any work.
	since, err := parseSince(cfg.since(), now())
	if err != nil {
		return report, usageErrorf("%v", err)
	}
	filter, err := parseFilter(cfg.filter())
	if err != nil {
		return report, usageErrorf("%v", err)
	}

	var changed changedSinceSet
	if ref := cfg.changedSince(); ref != "" {
		set, changedErr := resolveChangedSince(ref)
		switch {
		case errors.Is(changedErr, errGitUnavailable):
			// Per --changed-since's own documentation: narrowing is a
			// speed-up, not a correctness requirement, so a repository
			// that is not under git at all still gets a full verify.
			if !machine {
				fmt.Fprintf(stderr,
					"warning: --changed-since %s: %v; running a full verify instead\n", ref, changedErr)
			}
		case changedErr != nil:
			return report, usageErrorf("%v", changedErr)
		default:
			changed = set
		}
	}

	if len(args) == 0 {
		args = []string{defaultVerifyDir}
	}

	paths, err := collectFixtures(args)
	if err != nil {
		return report, failureErrorf("%v", err)
	}
	if len(paths) == 0 {
		return report, failureErrorf("no fixture files found in %s", strings.Join(args, ", "))
	}

	src, err := openSource(cfg)
	if err != nil {
		return report, err
	}

	cache := loadVerifyCache(cfg.verifyCachePath())

	checks := make([]fixtureCheck, len(paths))
	verifyFixtureSet(cmd, cfg, src, cache, filter, since, changed, stdout, stderr, paths, checks, cfg.concurrency())
	checks = append(checks, bundleGaps(args, stderr)...)

	return reportChecks(cfg, src, cache, checks, machine, stdout, stderr, report)
}

// reportChecks prints the checks in order, applies --update, counts the
// outcomes into report, saves the cache and returns the run's error: a
// failure when any fixture could not be checked, drift when any drifted.
func reportChecks(
	cfg *config,
	src capture.Source,
	cache *verifyCache,
	checks []fixtureCheck,
	machine bool,
	stdout, stderr io.Writer,
	report *VerifyReport,
) (*VerifyReport, error) {
	var checked, matched, drifted, skipped, errored, filtered, updated int
	var refused []string
	for i := range checks {
		ch := &checks[i]
		if !machine {
			fmt.Fprint(ch.target, ch.line)
			if ch.diff != "" {
				fmt.Fprint(stderr, ch.diff)
			}
		}

		var rewritten *golden.Fixture
		if cfg.update() && ch.recaptured != nil {
			fixture, diff, err := updateFixture(src, ch.item.Path, ch.fixture, *ch.recaptured, cfg.updateDryRun())
			switch {
			case err != nil:
				ch.item.UpdateError = err.Error()
			default:
				ch.item.Updated = true
				ch.item.UpdateError = ""
				updated++
				rewritten = fixture
				if !machine {
					verb := "updated"
					if cfg.updateDryRun() {
						verb = "would update"
					}
					fmt.Fprintf(stdout, "%-40s %s from %s\n", ch.item.Path, verb, ch.fixture.Captured.TxHash)
					fmt.Fprint(stdout, diff)
				}
			}
		}
		if cfg.update() && ch.item.UpdateError != "" {
			refused = append(refused, fmt.Sprintf("%s: %s", ch.item.Path, ch.item.UpdateError))
		}

		switch ch.item.Status {
		case statusMatched:
			matched++
			cache.record(ch.item.Path, ch.fixture, outcomeOK)
		case statusDrifted:
			drifted++
			if rewritten != nil && !cfg.updateDryRun() {
				cache.record(ch.item.Path, rewritten, outcomeOK)
			} else {
				cache.record(ch.item.Path, ch.fixture, outcomeDrifted)
			}
		case statusErrored:
			errored++
			cache.record(ch.item.Path, ch.fixture, outcomeErrored)
		case statusFiltered:
			filtered++
		case statusSkipped:
			skipped++
		}
		if ch.counted {
			checked++
		}

		report.Results = append(report.Results, ch.item)
	}

	if err := cache.save(cfg.verifyCachePath()); err != nil && !machine {
		// The cache only saves work, so failing to write it is worth
		// saying but is not worth failing the run over.
		fmt.Fprintf(stderr, "warning: could not write the verification cache: %v\n", err)
	}

	// Total counts every fixture the run accounted for: the ones it
	// checked, and the ones the narrowing settings left out of the check.
	report.Total = len(report.Results)
	report.Matched = matched
	report.Drifted = drifted
	report.Skipped = skipped
	report.Errored = errored
	report.Filtered = filtered
	report.Updated = updated

	if !machine {
		fmt.Fprintf(stdout, "\n%d checked: %d ok, %d drifted, %d skipped",
			checked, matched, drifted, skipped)
		if errored > 0 {
			fmt.Fprintf(stdout, ", %d errored", errored)
		}
		if filtered > 0 {
			fmt.Fprintf(stdout, ", %d filtered", filtered)
		}
		if cfg.update() {
			if cfg.updateDryRun() {
				fmt.Fprintf(stdout, ", %d would be updated", updated)
			} else {
				fmt.Fprintf(stdout, ", %d updated", updated)
			}
		}
		fmt.Fprintln(stdout)
		if len(refused) > 0 {
			fmt.Fprintf(stdout, "\nnot updated:\n")
			for _, line := range refused {
				fmt.Fprintf(stdout, "  %s\n", line)
			}
		}
	}

	if errored > 0 {
		return report, failureErrorf("%d fixture(s) could not be checked", errored)
	}
	// A drifted fixture --update rewrote no longer drifts; a dry run leaves
	// every one of them as it was.
	remaining := drifted
	if cfg.update() && !cfg.updateDryRun() {
		remaining -= updated
	}
	if remaining > 0 {
		return report, driftErrorf("%d fixture(s) no longer match the chain", remaining)
	}
	return report, nil
}

// checkFixture checks one fixture and buffers its rendering, without writing
// to the terminal. Fixtures checked concurrently only touch their own
// fixtureCheck, so nothing here needs a lock.
func isSimulationCapturePath(path string) bool {
	return strings.HasSuffix(path, "simulation.json")
}

func checkSimulationCapture(cmd *cobra.Command, cfg *config, src capture.Source, stdout, stderr io.Writer, path string) fixtureCheck {
	ch := fixtureCheck{item: VerifyItemResult{Path: path, Type: "Simulation"}}
	simCap, err := capture.LoadCaptureSimulation(path)
	if err != nil {
		ch.item.Status = statusErrored
		ch.item.Error = err.Error()
		ch.line = fmt.Sprintf("%-40s ERROR   %v\n", path, err)
		ch.target = stderr
		ch.counted = true
		return ch
	}
	simSrc, ok := src.(simulate.Source)
	if !ok || simCap.Request == nil {
		ch.item.Status = statusSkipped
		ch.item.Error = "source cannot re-simulate this fixture"
		ch.line = fmt.Sprintf("%-40s SKIP    source cannot re-simulate this fixture\n", path)
		ch.target = stdout
		ch.counted = true
		return ch
	}
	// baseline from captured response
	baseline, err := simulate.Simulate(cmd.Context(), &fixedSimulationSource{resp: simCap.Resp}, simCap.Request.Transaction)
	// fixed source returns rejection as result; Simulate only errors on decode/network issues
	if err != nil {
		ch.item.Status = statusErrored
		ch.item.Error = err.Error()
		ch.line = fmt.Sprintf("%-40s ERROR   %v\n", path, err)
		ch.target = stderr
		ch.counted = true
		return ch
	}
	current, err := simulate.Simulate(cmd.Context(), simSrc, simCap.Request.Transaction)
	if err != nil {
		ch.item.Status = statusErrored
		ch.item.Error = err.Error()
		ch.line = fmt.Sprintf("%-40s ERROR   %v\n", path, err)
		ch.target = stderr
		ch.counted = true
		return ch
	}
	tol := cfg.simTolerance() / 100.0
	budget := simulate.Budget{
		Instructions: simulate.BudgetLimit{Relative: tol},
		ReadBytes:    simulate.BudgetLimit{Relative: tol},
		WriteBytes:   simulate.BudgetLimit{Relative: tol},
		MinFee:       simulate.BudgetLimit{Relative: tol},
		Footprint:    simulate.BudgetLimit{Relative: tol},
	}
	report := simulate.Compare(*baseline, *current, budget)
	ch.item.DiffCount = 0
	for _, d := range report.Deltas {
		ch.item.Diffs = append(ch.item.Diffs, VerifyDiff{Path: d.Name, Op: d.Status, Before: d.Baseline, After: d.Current})
		if d.Status == "regressed" || d.Status == "improved" {
			ch.item.DiffCount++
			ch.item.DiffPaths = append(ch.item.DiffPaths, fmt.Sprintf("%s(%+.2f%%)", d.Name, d.Percent))
		}
	}
	if report.Regressed {
		ch.item.Status = statusDrifted
		ch.line = fmt.Sprintf("%-40s DRIFTED simulation resource regression\n", path)
		ch.target = stderr
		ch.counted = true
		var b strings.Builder
		for _, d := range report.Deltas {
			fmt.Fprintf(&b, "  %s: %d -> %d (%+.2f%%) %s\n", d.Name, d.Baseline, d.Current, d.Percent, d.Status)
		}
		ch.diff = b.String()
		return ch
	}
	if cfg.updateBaseline() && (report.Improved || report.Regressed) {
		// Re-run to obtain raw response and rewrite baseline.
		if rawSrc, ok := src.(capture.SimulationSource); ok {
			fresh, simErr := capture.Simulate(cmd.Context(), rawSrc, *simCap.Request)
			if fresh != nil {
				fresh.Format = simCap.Format
				_ = simErr
				if err := fresh.Save(path); err == nil {
					ch.line = fmt.Sprintf("%-40s UPDATED baseline\n", path)
					ch.target = stdout
					ch.counted = true
					ch.item.Status = statusMatched
					return ch
				}
			}
		}
	}
	ch.item.Status = statusMatched
	if report.Improved {
		ch.line = fmt.Sprintf("%-40s ok (improved)\n", path)
	} else {
		ch.line = fmt.Sprintf("%-40s ok\n", path)
	}
	ch.target = stdout
	ch.counted = true
	return ch
}

type fixedSimulationSource struct {
	resp *protocol.SimulateTransactionResponse
}

func (f *fixedSimulationSource) SimulateTransaction(ctx context.Context, req protocol.SimulateTransactionRequest) (*protocol.SimulateTransactionResponse, error) {
	return f.resp, nil
}

func checkFixture(
	cmd *cobra.Command,
	cfg *config,
	src capture.Source,
	cache *verifyCache,
	filter *fixtureFilter,
	since time.Time,
	changed changedSinceSet,
	stdout, stderr io.Writer,
	path string,
) fixtureCheck {
	if isSimulationCapturePath(path) {
		return checkSimulationCapture(cmd, cfg, src, stdout, stderr, path)
	}
	ch := fixtureCheck{item: VerifyItemResult{Path: path}}

	f, loadErr := golden.Load(path)
	if loadErr != nil {
		ch.item.Status = statusErrored
		ch.item.Error = loadErr.Error()
		ch.line = fmt.Sprintf("%-40s ERROR   %v\n", path, loadErr)
		ch.target = stderr
		ch.counted = true
		return ch
	}
	ch.fixture = f
	ch.item.Type = f.Type

	// A fixture the filters exclude is not checked at all, and is reported
	// as filtered rather than quietly passing.
	if reason, excluded := excludedBy(filter, since, changed, path, f); excluded {
		ch.item.Status = statusFiltered
		ch.item.Error = reason
		ch.line = fmt.Sprintf("%-40s FILTERED %s\n", path, reason)
		ch.target = stdout
		return ch
	}

	// A fixture captured from an ephemeral local network cannot be expected
	// to match anywhere else, so it is skipped rather than reported as
	// drift — unless --include-local asks for it to be checked anyway.
	if f.Captured != nil && capture.NormalizeNetwork(f.Captured.Network) == capture.NetworkLocal && !cfg.includeLocal() {
		reason := "captured from an ephemeral local network"
		ch.item.Status = statusSkipped
		ch.item.Error = reason
		ch.line = fmt.Sprintf("%-40s SKIP    %s\n", path, reason)
		ch.target = stdout
		ch.counted = true
		return ch
	}

	// Under --drifted-only a fixture whose last check matched the chain,
	// and which has not changed since, is left alone.
	if cfg.driftedOnly() {
		if entry, known := cache.lookup(path, f); known && entry.Outcome == outcomeOK {
			ch.item.Status = statusSkipped
			ch.item.Error = fmt.Sprintf("last check on %s matched the chain", entry.CheckedAt)
			ch.line = fmt.Sprintf("%-40s SKIP    last check on %s matched the chain\n",
				path, entry.CheckedAt)
			ch.target = stdout
			return ch
		}
	}

	var res capture.VerifyResult
	if cfg.update() && maskedFixture(f) {
		// Masked fixtures cannot be compared with the chain directly; under
		// --update they are compared with a re-capture masked the same way,
		// so a legitimately drifted one can be rewritten without unmasking.
		var rec *capture.Record
		res, rec = verifyByRecapture(cmd.Context(), src, path, f)
		ch.recaptured = rec
	} else {
		res = capture.Verify(cmd.Context(), src, path, f)
	}
	classifyResult(cmd.Context(), cfg, src, &ch, f, res, stdout, stderr)
	return ch
}

// classifyResult turns a fixture's verification result into its status,
// its line and, for drift, its rendered diff. Under --update it also
// prepares the re-capture of a drifted fixture.
func classifyResult(
	ctx context.Context,
	cfg *config,
	src capture.Source,
	ch *fixtureCheck,
	f *golden.Fixture,
	res capture.VerifyResult,
	stdout, stderr io.Writer,
) {
	path := ch.item.Path
	switch {
	case res.Err != nil && errors.Is(res.Err, capture.ErrNotFound):
		// The transaction is gone from the network, so the fixture can no
		// longer be checked against it. It counts as drift.
		ch.item.Status = statusDrifted
		ch.item.Error = res.Err.Error()
		ch.line = fmt.Sprintf("%-40s GONE    %v\n", path, res.Err)
		ch.target = stderr
		ch.counted = true
	case res.Err != nil && uncheckable(f):
		// No capture provenance: there is nothing to re-fetch, so the
		// fixture is skipped but it was still looked at.
		ch.item.Status = statusSkipped
		ch.item.Error = res.Err.Error()
		ch.line = fmt.Sprintf("%-40s SKIP    %v\n", path, res.Err)
		ch.target = stdout
		ch.counted = true
	case res.Err != nil:
		// The endpoint or the file failed, so this fixture was not
		// checked. That is not drift and must not be counted as a pass.
		ch.item.Status = statusErrored
		ch.item.Error = res.Err.Error()
		ch.line = fmt.Sprintf("%-40s ERROR   %v\n", path, res.Err)
		ch.target = stderr
		ch.counted = true
	case res.Match:
		ch.item.Status = statusMatched
		ch.line = fmt.Sprintf("%-40s ok\n", path)
		ch.target = stdout
		ch.counted = true
	default:
		ch.item.Status = statusDrifted
		ch.line = fmt.Sprintf("%-40s DRIFTED\n", path)
		if res.TTLChange != nil {
			ch.item.TTLChange = res.TTLChange.String()
			ch.line = fmt.Sprintf("%-40s DRIFTED %s\n", path, ch.item.TTLChange)
		}
		if f.Captured != nil && f.Captured.Protocol != 0 {
			if ps, ok := src.(capture.ProtocolSource); ok && f.Captured.Ledger > 0 {
				if current, perr := ps.Protocol(ctx, f.Captured.Ledger); perr == nil && current != 0 && current != f.Captured.Protocol {
					note := fmt.Sprintf("protocol changed %d -> %d since capture", f.Captured.Protocol, current)
					if ch.item.TTLChange != "" {
						ch.line = fmt.Sprintf("%-40s DRIFTED %s; %s\n", path, ch.item.TTLChange, note)
					} else {
						ch.line = fmt.Sprintf("%-40s DRIFTED %s\n", path, note)
					}
					ch.item.Error = note
				}
			}
		}
		ch.target = stderr
		ch.counted = true
		if res.Diff != nil {
			// Render into a buffer instead of straight to stderr, so a
			// concurrent run can print the diff beside its line in order.
			var diffBuf bytes.Buffer
			format := lensformat.NewDiffFormatter(
				lensformat.WithDiffPalette(lensformat.PaletteFor(&diffBuf, cfg.colorMode())))
			if fErr := format.Format(&diffBuf, res.Diff); fErr != nil {
				fmt.Fprintf(&diffBuf, "  (could not render the diff: %v)\n", fErr)
			}
			ch.diff = diffBuf.String()
			ch.item.DiffCount = len(res.Diff.Changes)
			ch.item.DiffPaths, ch.item.Diffs = diffDetails(res.Diff)
		}
		if cfg.update() && ch.recaptured == nil {
			rec, err := capture.Recapture(ctx, src, f)
			if err != nil {
				ch.item.UpdateError = err.Error()
			} else {
				ch.recaptured = &rec
			}
		}
	}
	if cfg.update() && ch.item.Status != statusDrifted {
		ch.recaptured = nil
	}
	if cfg.update() && ch.item.UpdateError == "" {
		ch.item.UpdateError = updateRefusal(f, res.Err)
	}
}

// uncheckable reports whether a fixture has nothing on the network to be
// checked against: written by hand, captured with --sanitize, or a negative
// fixture from focus mutate. Such a fixture is skipped, never counted as
// drift.
func uncheckable(f *golden.Fixture) bool {
	switch {
	case f.Captured == nil:
		return true
	case f.Captured.Sanitized, f.Captured.Mutated, f.Captured.Anonymized:
		return true
	case f.Captured.TxHash == "":
		return !capture.IsLedgerHeaderFixture(f)
	}
	return false
}

// verifyFixtureSet checks every fixture with a bounded pool of workers.
//
// Fixtures are independent, and the endpoint is the slow part, so several are
// checked at once. The pool is sized by --concurrency and capped at the
// number of fixtures, so a small suite does not start a goroutine per core
// and a large one does not start a goroutine per fixture: a fixed set of
// workers pulls indexes from a queue instead.
//
// Each worker writes only its own index in checks, so no lock is needed and
// the caller can print the results in path order however the checks were
// scheduled.
func verifyFixtureSet(
	cmd *cobra.Command,
	cfg *config,
	src capture.Source,
	cache *verifyCache,
	filter *fixtureFilter,
	since time.Time,
	changed changedSinceSet,
	stdout, stderr io.Writer,
	paths []string,
	checks []fixtureCheck,
	workers int,
) {
	if workers < 1 {
		workers = 1
	}
	if workers > len(paths) {
		workers = len(paths)
	}
	if workers == 0 {
		return
	}

	queue := make(chan int)

	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range queue {
				checks[i] = checkFixture(cmd, cfg, src, cache, filter, since, changed, stdout, stderr, paths[i])
			}
		}()
	}

	for i := range paths {
		queue <- i
	}
	close(queue)
	wg.Wait()
}

// diffDetails names the fields a diff reports as changed, and describes each
// change.
//
// The paths are lens's own, so a path in the JSON report is the same path
// the command-line diff prints and the same one a failure message quotes. The
// values are lens's decoded scalars, so they serialize as the JSON types a
// script expects rather than as a rendered string.
func diffDetails(diff *lens.DiffResult) ([]string, []VerifyDiff) {
	if diff == nil || len(diff.Changes) == 0 {
		return nil, nil
	}
	paths := make([]string, 0, len(diff.Changes))
	diffs := make([]VerifyDiff, 0, len(diff.Changes))
	for _, change := range diff.Changes {
		paths = append(paths, change.Path)
		diffs = append(diffs, VerifyDiff{
			Path:   change.Path,
			Op:     change.Op.String(),
			Before: change.Before,
			After:  change.After,
		})
	}
	return paths, diffs
}

// writeVerifyReport prints the report as an indented JSON document.
//
// It is indented rather than compact so a reader — human or machine — can
// see what the document holds, and so the file a pipeline saves is
// reviewable in a pull request.
func writeVerifyReport(w io.Writer, report *VerifyReport) error {
	data, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return fmt.Errorf("rendering the report: %w", err)
	}
	if _, err := fmt.Fprintln(w, string(data)); err != nil {
		return err
	}
	return nil
}

// newLintCmd builds the command that checks fixtures for corruption.
//
// The check is static: no network, no chain, no test run. A fixture that
// was hand-edited, or merged badly, should be caught while it is being
// written rather than when a test fails weeks later.
func newLintCmd(stdout, stderr io.Writer) *cobra.Command {
	maxUncompressed := "1MB"
	cmd := &cobra.Command{
		Use:   "lint [paths...]",
		Short: "Check golden fixtures for corruption",
		Long: `Check every fixture for the problems that would otherwise surface only
when a test fails.

The checks are static: nothing is fetched, nothing is run and no test is
executed. A fixture is checked for valid JSON, for fields a fixture has and
no others, for the format this version reads, for an XDR that is valid
base64 and decodes as the type the fixture claims, and for a capture
timestamp that is RFC3339.

Paths may be files, directories or patterns. A directory is searched all the
way down, so fixtures kept in subdirectories are checked too; a pattern is
matched like a shell pattern, with "**" standing for any number of
directories. Hidden directories and the paths listed in a .focusignore file
are skipped.

With no path, testdata is checked.

Exit status is 0 when every fixture is clean and 1 when at least one has a
problem, so the command can be a step in CI.`,
		Example: `  focus lint testdata/
  focus lint testdata/envelope.golden.json
  focus lint 'testdata/**/*.golden.json'`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				args = []string{defaultVerifyDir}
			}

			threshold := parseSizeFlag(maxUncompressed)
			paths, err := collectFixtures(args)
			if err != nil {
				return failureErrorf("%v", err)
			}
			if len(paths) == 0 {
				return failureErrorf("no fixture files found in %s", strings.Join(args, ", "))
			}

			var clean, broken, problems int
			for _, path := range paths {
				info, err := os.Stat(path)
				if err == nil && !info.IsDir() {
					if info.Size() > threshold {
						fmt.Fprintf(stderr, "%-40s exceeds max-uncompressed (%s)\n", path, humanSize(info.Size()))
						problems++
						broken++
						continue
					}
				}
				found := golden.Lint(path)
				if len(found) == 0 {
					fmt.Fprintf(stdout, "%-40s ok\n", path)
					clean++
					continue
				}
				for _, problem := range found {
					fmt.Fprintf(stderr, "%-40s %v\n", path, problem)
					problems++
				}
				broken++
			}

			fmt.Fprintf(stdout, "\n%d checked: %d clean", len(paths), clean)
			if broken > 0 {
				fmt.Fprintf(stdout, ", %d with problems", broken)
			}
			fmt.Fprintln(stdout)

			if problems > 0 {
				return failureErrorf("%d problem(s) in %d fixture(s)", problems, broken)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&maxUncompressed, "max-uncompressed", "1MB", "Warn about uncompressed fixtures above this size (e.g. 1MB, 1KB)")
	return cmd
}

// parseSizeFlag parses a size string like "1MB" or "1KB" into bytes.
func parseSizeFlag(s string) int64 {
	s = strings.TrimSpace(s)
	s = strings.ToUpper(s)
	if len(s) == 0 {
		return 0
	}
	var mult int64 = 1
	numStr := s
	switch {
	case strings.HasSuffix(s, "KB"):
		mult = 1024
		numStr = s[:len(s)-2]
	case strings.HasSuffix(s, "MB"):
		mult = 1024 * 1024
		numStr = s[:len(s)-2]
	case strings.HasSuffix(s, "GB"):
		mult = 1024 * 1024 * 1024
		numStr = s[:len(s)-2]
	}
	var n int64
	if _, err := fmt.Sscanf(numStr, "%d", &n); err != nil || n == 0 {
		if _, err := fmt.Sscanf(s, "%d", &n); err != nil {
			return 0
		}
	}
	return n * mult
}

// humanSize formats a byte count as a human-readable string.
func humanSize(n int64) string {
	if n >= 1024*1024 {
		return fmt.Sprintf("%d MB", n/(1024*1024))
	}
	if n >= 1024 {
		return fmt.Sprintf("%d KB", n/1024)
	}
	return fmt.Sprintf("%d B", n)
}
