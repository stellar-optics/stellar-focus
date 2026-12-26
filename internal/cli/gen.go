package cli

// The gen command: write code and configuration derived from fixtures.
//
// Both generators are deterministic — the same inputs always render the
// same bytes — which is what makes --check possible: render to memory,
// compare with the file on disk, exit 2 on a difference. That mirrors
// gofmt -l and focus fmt --check, so a CI step that runs it reads the way
// those do.

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// defaultReplayTestFile is the file focus gen test writes when --out names a
// directory.
const defaultReplayTestFile = "focus_replay_test.go"

// defaultWorkflowPath is where focus gen ci writes the workflow.
const defaultWorkflowPath = ".github/workflows/focus-verify.yml"

func newGenCmd(cfg *config, stdout io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "gen",
		Short: "Generate replay tests and CI workflows from fixtures",
		Long: `Generate files derived from fixtures: Go replay tests (focus gen test) and
CI workflows that re-verify fixtures on a schedule (focus gen ci).

Every generator is deterministic: the same inputs always produce the same
bytes, so a generated file can be committed and checked for staleness with
--check, which exits with status 2 when the file on disk would change.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(newGenTestCmd(stdout), newGenCICmd(cfg, stdout))
	return cmd
}

func newGenTestCmd(stdout io.Writer) *cobra.Command {
	var (
		pkg      string
		out      string
		require  bool
		parallel bool
		check    bool
	)

	cmd := &cobra.Command{
		Use:   "test [paths...]",
		Short: "Generate a Go replay test from captured fixtures",
		Long: `Generate one table-driven Go test that replays every fixture: it loads each
fixture file and checks it against the payload that was captured, and for a
transaction envelope also checks the operation types. A fixture edited by
hand, or a decoder that changed underneath it, then fails as an ordinary test
with a field-level diff.

Paths may be files, directories or patterns, as for focus verify; with no
path, testdata is used. Fixtures written by focus mutate are left out: they
are corrupt on purpose and have nothing to replay.

--out names the _test.go file to write, or a directory to write
focus_replay_test.go into. Fixture paths in the generated file are relative to
its directory, so the test runs from its own package.

The output is gofmt-clean and deterministic: the same fixtures and flags give
byte-identical output, and the header names the command and focus version
that produced it. With --check nothing is written; the command exits with
status 2 when the file is missing or would change, for CI.`,
		Example: `  focus capture tx 2b2e276a… --out testdata/
  focus gen test testdata/ --package mypkg_test --out replay_test.go

  # Stop each fixture at its first mismatch, and run fixtures in parallel
  focus gen test testdata/ --package mypkg_test --out replay_test.go --require --parallel

  # In CI: fail when the generated test is stale
  focus gen test testdata/ --package mypkg_test --out replay_test.go --check`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if pkg == "" {
				return usageErrorf("give the package of the generated file with --package")
			}
			if out == "" {
				return usageErrorf("give the file or directory to write with --out")
			}
			if len(args) == 0 {
				args = []string{defaultVerifyDir}
			}

			target, err := replayTestPath(out)
			if err != nil {
				return err
			}

			fixtures, skipped, err := replayFixtures(args, filepath.Dir(target))
			if err != nil {
				return err
			}
			for _, path := range skipped {
				fmt.Fprintf(stdout, "%-40s skipped (a mutated negative fixture)\n", path)
			}

			command := genTestCommand(args, pkg, out, require, parallel)
			src, err := capture.GenerateReplaySuite(fixtures, capture.ReplaySuiteOptions{
				Package:   pkg,
				Require:   require,
				Parallel:  parallel,
				Generator: "focus gen test",
				Header:    generatedHeader(command),
			})
			if err != nil {
				return failureErrorf("%v", err)
			}

			return writeGenerated(stdout, target, src, check, command,
				fmt.Sprintf("%d fixture(s)", len(fixtures)))
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&pkg, "package", "", "package clause of the generated file, e.g. mypkg_test (required)")
	flags.StringVarP(&out, "out", "o", "", "the _test.go file to write, or a directory for "+defaultReplayTestFile+" (required)")
	flags.BoolVar(&require, "require", false, "make every check fatal, through pkg/focus/require")
	flags.BoolVar(&parallel, "parallel", false, "run the replay and each fixture with t.Parallel")
	flags.BoolVar(&check, "check", false, "write nothing; exit with status 2 if the file is missing or stale")
	return cmd
}

// replayTestPath resolves --out to the file a replay test is written to.
func replayTestPath(out string) (string, error) {
	if strings.HasSuffix(out, ".go") {
		if !strings.HasSuffix(out, "_test.go") {
			return "", usageErrorf("--out %s must be a _test.go file: the generated code is a test", out)
		}
		return out, nil
	}
	if info, err := os.Stat(out); err == nil && !info.IsDir() {
		return "", usageErrorf("--out %s is a file but not a _test.go file", out)
	}
	return filepath.Join(out, defaultReplayTestFile), nil
}

// replayFixtures loads the fixtures a replay test covers, in a stable order,
// with each fixture path made relative to the generated file's directory.
//
// Mutated negative fixtures are returned separately: they are corrupt on
// purpose, and a replay of them would only fail.
func replayFixtures(args []string, outDir string) ([]*capture.CaptureFixture, []string, error) {
	paths, err := collectFixtures(args)
	if err != nil {
		return nil, nil, failureErrorf("%v", err)
	}
	paths = uniqueSorted(paths)
	if len(paths) == 0 {
		return nil, nil, failureErrorf("no fixture files found in %s", strings.Join(args, ", "))
	}

	absOut, err := filepath.Abs(outDir)
	if err != nil {
		return nil, nil, failureErrorf("resolving %s: %v", outDir, err)
	}

	names := replayNames(paths)
	var fixtures []*capture.CaptureFixture
	var skipped []string
	for _, path := range paths {
		f, err := golden.Load(path)
		if err != nil {
			return nil, nil, failureErrorf("%v", err)
		}
		if f.Captured != nil && f.Captured.Mutated {
			skipped = append(skipped, path)
			continue
		}
		abs, err := filepath.Abs(path)
		if err != nil {
			return nil, nil, failureErrorf("resolving %s: %v", path, err)
		}
		rel, err := filepath.Rel(absOut, abs)
		if err != nil {
			return nil, nil, failureErrorf("relating %s to %s: %v", path, outDir, err)
		}
		fixtures = append(fixtures, &capture.CaptureFixture{
			Name:        names[path],
			Fixture:     f,
			FixturePath: filepath.ToSlash(rel),
		})
	}
	if len(fixtures) == 0 {
		return nil, skipped, failureErrorf("no replayable fixtures in %s", strings.Join(args, ", "))
	}
	return fixtures, skipped, nil
}

// replayNames names each fixture's table row after its file, falling back
// to its whole path for two files that share a name in different
// directories.
func replayNames(paths []string) map[string]string {
	base := make(map[string]int, len(paths))
	for _, path := range paths {
		base[trimFixtureSuffix(filepath.Base(path))]++
	}
	names := make(map[string]string, len(paths))
	for _, path := range paths {
		name := trimFixtureSuffix(filepath.Base(path))
		if base[name] > 1 {
			name = trimFixtureSuffix(filepath.ToSlash(filepath.Clean(path)))
		}
		names[path] = name
	}
	return names
}

// trimFixtureSuffix drops the golden suffix from a fixture path.
func trimFixtureSuffix(name string) string {
	for _, suffix := range fixtureSuffixes {
		if strings.HasSuffix(name, suffix) {
			return strings.TrimSuffix(name, suffix)
		}
	}
	return strings.TrimSuffix(name, filepath.Ext(name))
}

// uniqueSorted sorts paths and drops duplicates, so overlapping arguments
// and the order they were given in do not change the generated file.
func uniqueSorted(paths []string) []string {
	out := append([]string(nil), paths...)
	sort.Strings(out)
	n := 0
	for i, path := range out {
		if i > 0 && path == out[n-1] {
			continue
		}
		out[n] = path
		n++
	}
	return out[:n]
}

// genTestCommand renders the canonical command line that regenerates a
// replay test, for its header.
func genTestCommand(args []string, pkg, out string, require, parallel bool) string {
	parts := []string{"focus", "gen", "test"}
	for _, arg := range args {
		parts = append(parts, shellWord(arg))
	}
	parts = append(parts, "--package", shellWord(pkg), "--out", shellWord(out))
	if require {
		parts = append(parts, "--require")
	}
	if parallel {
		parts = append(parts, "--parallel")
	}
	return strings.Join(parts, " ")
}

// generatedHeader is the comment a generated file carries under its "Code
// generated" line: how to regenerate it, and which focus produced it.
func generatedHeader(command string) []string {
	return []string{
		"",
		"Regenerate with:",
		"",
		"\t" + command,
		"",
		"focus version: " + Version,
	}
}

// shellSafe matches a word a POSIX shell reads literally.
var shellSafe = regexp.MustCompile(`^[A-Za-z0-9_./=:,+@%-]+$`)

// shellWord quotes s for a POSIX shell, so a regenerate command copied out
// of a header runs as written.
func shellWord(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// writeGenerated writes a generated file, or with check compares it with the
// file on disk and reports drift with exit status 2.
func writeGenerated(stdout io.Writer, path string, content []byte, check bool, command, what string) error {
	existing, err := os.ReadFile(path)
	switch {
	case err == nil:
	case errors.Is(err, fs.ErrNotExist):
		existing = nil
	default:
		return failureErrorf("reading %s: %v", path, err)
	}
	upToDate := err == nil && bytes.Equal(existing, content)

	if check {
		if upToDate {
			fmt.Fprintf(stdout, "%s is up to date\n", path)
			return nil
		}
		if existing == nil {
			return driftErrorf("%s does not exist; generate it with:\n  %s", path, command)
		}
		return driftErrorf("%s is stale; regenerate it with:\n  %s", path, command)
	}

	if upToDate {
		fmt.Fprintf(stdout, "%s is up to date (%s)\n", path, what)
		return nil
	}
	if dir := filepath.Dir(path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return failureErrorf("creating %s: %v", dir, err)
		}
	}
	if err := os.WriteFile(path, content, 0o644); err != nil {
		return failureErrorf("writing %s: %v", path, err)
	}
	fmt.Fprintf(stdout, "wrote %s (%s)\n", path, what)
	return nil
}

func newGenCICmd(cfg *config, stdout io.Writer) *cobra.Command {
	var (
		provider     string
		schedule     string
		paths        []string
		out          string
		focusVersion string
		check        bool
	)

	cmd := &cobra.Command{
		Use:   "ci",
		Short: "Generate a CI workflow that re-verifies fixtures on a schedule",
		Long: `Generate a CI workflow that installs focus and runs focus verify on a
schedule, so fixtures that drift from the chain are noticed without anyone
re-running the check by hand.

The GitHub Actions workflow restores the verify cache, writes a JUnit report
and uploads it, and summarizes the run on the job page. Its actions are pinned
by commit SHA and it asks for no more than contents: read, so the file
does not bring weaker supply-chain practice into the repository it lands in.

--network (the global flag) chooses the network the fixtures are verified
against. --focus-version chooses the focus release the workflow installs; it
defaults to this binary's version when it is a release, and to latest
otherwise.

The output is deterministic, and its header names the command and focus
version that produced it. With --check nothing is written; the command exits
with status 2 when the file is missing or would change.

GitHub Actions is the only provider so far.`,
		Example: `  focus gen ci --provider github --out .github/workflows/focus-verify.yml
  focus gen ci --schedule '0 6 * * 1' --paths testdata/ --network testnet
  focus gen ci --paths testdata/ --paths contracts/testdata/ --network mainnet

  # In CI: fail when the workflow is stale
  focus gen ci --paths testdata/ --check`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if focusVersion == "" {
				focusVersion = defaultFocusVersion()
			}
			command := genCICommand(provider, schedule, paths, cfg.network(), out, cmd.Flags().Changed("focus-version"), focusVersion)

			header := generatedHeader(command)
			for i := range header {
				header[i] = strings.ReplaceAll(header[i], "\t", "  ")
			}
			content, err := capture.GenerateVerifyWorkflow(provider, capture.VerifyWorkflowOptions{
				Schedule:     schedule,
				Paths:        paths,
				Network:      cfg.network(),
				FocusVersion: focusVersion,
				Generator:    "focus gen ci",
				Header:       header,
			})
			if err != nil {
				return usageErrorf("%v", err)
			}
			return writeGenerated(stdout, out, content, check, command, provider+" workflow")
		},
	}

	flags := cmd.Flags()
	flags.StringVar(&provider, "provider", "github",
		"CI system to generate for: "+strings.Join(capture.CIProviders(), ", "))
	flags.StringVar(&schedule, "schedule", capture.DefaultVerifySchedule, "cron schedule the workflow runs on")
	flags.StringArrayVar(&paths, "paths", []string{defaultVerifyDir + "/"},
		"fixture file, directory or pattern to verify; repeat for several")
	flags.StringVarP(&out, "out", "o", defaultWorkflowPath, "file to write the workflow to")
	flags.StringVar(&focusVersion, "focus-version", "",
		"focus release the workflow installs, e.g. v1.2.3 or latest")
	flags.BoolVar(&check, "check", false, "write nothing; exit with status 2 if the file is missing or stale")
	return cmd
}

// releaseVersion matches a release build's version string.
var releaseVersion = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+`)

// defaultFocusVersion is the focus release a generated workflow installs:
// this binary's own version when it is a release, latest otherwise.
func defaultFocusVersion() string {
	if releaseVersion.MatchString(Version) {
		return Version
	}
	return "latest"
}

// genCICommand renders the canonical command line that regenerates a
// workflow, for its header.
func genCICommand(provider, schedule string, paths []string, network, out string, pinned bool, version string) string {
	parts := []string{"focus", "gen", "ci", "--provider", shellWord(provider), "--schedule", shellWord(schedule)}
	for _, path := range paths {
		parts = append(parts, "--paths", shellWord(path))
	}
	parts = append(parts, "--network", shellWord(network), "--out", shellWord(out))
	if pinned {
		parts = append(parts, "--focus-version", shellWord(version))
	}
	return strings.Join(parts, " ")
}
