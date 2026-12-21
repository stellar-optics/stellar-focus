package capture

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"text/template"

	"github.com/stellar-optics/stellar-focus/internal/atomicwrite"
)

// GeneratedReplayTest is one replay test produced by batch code generation.
type GeneratedReplayTest struct {
	// FixturePath is the fixture the test replays, as given.
	FixturePath string
	// OutPath is the file the generated test is written to.
	OutPath string
	// Source is the formatted Go source.
	Source string
}

// GenerateReplayTestBatch renders replay tests for many captured fixtures.
//
// Every fixture is checked before any source is generated, so a bad entry
// fails the batch rather than leaving half a directory of tests behind. The
// fixture path written into each test is relative to outputDir, which is where
// the generated files will live.
func GenerateReplayTestBatch(fixtures []*CaptureFixture, outputDir string) ([]GeneratedReplayTest, error) {
	if outputDir == "" {
		return nil, fmt.Errorf("batch code generation: an output directory is required")
	}

	out := make([]GeneratedReplayTest, 0, len(fixtures))
	for i, fixture := range fixtures {
		if fixture == nil {
			return nil, fmt.Errorf("batch code generation: fixture %d is nil", i)
		}

		fixturePath := fixture.FixturePath
		if fixturePath == "" {
			return nil, fmt.Errorf("batch code generation: fixture %d has no path", i)
		}
		rel, err := filepath.Rel(outputDir, fixturePath)
		if err != nil {
			return nil, fmt.Errorf("batch code generation: relating %s to %s: %w", fixturePath, outputDir, err)
		}

		generated := *fixture
		generated.FixturePath = rel
		source, err := GenerateReplayTest(&generated)
		if err != nil {
			return nil, fmt.Errorf("batch code generation for %s: %w", fixturePath, err)
		}

		name := generated.Name
		if name == "" {
			name = fixtureNameFromPath(fixturePath)
		}
		outPath := filepath.Join(outputDir, name+"_test.go")
		out = append(out, GeneratedReplayTest{
			FixturePath: fixturePath,
			OutPath:     outPath,
			Source:      source,
		})
	}
	return out, nil
}

// WriteReplayTests generates replay tests for many fixtures and writes them to
// outputDir, creating the directory if needed. It returns the paths written, in
// the same order as the fixtures.
func WriteReplayTests(fixtures []*CaptureFixture, outputDir string) ([]string, error) {
	generated, err := GenerateReplayTestBatch(fixtures, outputDir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(outputDir, 0o755); err != nil {
		return nil, fmt.Errorf("creating %s: %w", outputDir, err)
	}

	paths := make([]string, len(generated))
	for i, test := range generated {
		if err := atomicwrite.WriteFile(test.OutPath, []byte(test.Source), 0o644); err != nil {
			return nil, fmt.Errorf("writing %s: %w", test.OutPath, err)
		}
		paths[i] = test.OutPath
	}
	return paths, nil
}

// CIWorkflowOptions configures a generated GitHub Actions verification job.
type CIWorkflowOptions struct {
	// Schedule is a GitHub Actions cron expression. Empty uses every six hours.
	Schedule string
	// FixturePath is a file or directory accepted by focus verify. Empty uses testdata.
	FixturePath string
}

// GenerateCIWorkflow returns a deterministic GitHub Actions workflow that
// builds focus from the checked-out repository and verifies fixtures on testnet.
func GenerateCIWorkflow(options CIWorkflowOptions) ([]byte, error) {
	schedule := options.Schedule
	if schedule == "" {
		schedule = "17 */6 * * *"
	}
	fixturePath := options.FixturePath
	if fixturePath == "" {
		fixturePath = "testdata"
	}
	if strings.ContainsAny(schedule+fixturePath, "\r\n\x00") {
		return nil, fmt.Errorf("schedule and fixture path must not contain line breaks or NUL bytes")
	}
	return []byte(fmt.Sprintf(`name: Stellar fixture verification

on:
  schedule:
    - cron: %s
  workflow_dispatch:

permissions:
  contents: read

jobs:
  verify:
    runs-on: ubuntu-latest
    steps:
      - uses: actions/checkout@v4
      - uses: actions/setup-go@v5
        with:
          go-version-file: go.mod
      - name: Build focus
        run: go build -o "$RUNNER_TEMP/focus" ./cmd/focus
      - name: Verify testnet fixtures
        run: "$RUNNER_TEMP/focus" verify --network testnet %s
`, strconv.Quote(schedule), strconv.Quote(fixturePath))), nil
}

// defaultGoVersions are the Go versions a generated workflow matrices over.
// The matrix catches regressions introduced by a new Go release as well as
// by a new protocol release.
var defaultGoVersions = []string{"1.25", "1.26"}

// defaultNetworks are the networks a generated workflow verifies against.
var defaultNetworks = []string{NetworkTestnet, NetworkMainnet}

// quotedStrings renders a string list as a YAML flow sequence of quoted
// strings, safe for the workflow's matrix.
func quotedStrings(values []string) string {
	quoted := make([]string, len(values))
	for i, v := range values {
		quoted[i] = strconv.Quote(v)
	}
	return "[" + strings.Join(quoted, ", ") + "]"
}

// hasString reports whether values contains v.
func hasString(values []string, v string) bool {
	for _, value := range values {
		if value == v {
			return true
		}
	}
	return false
}

// focusModulePath is the module path `go install` resolves the focus
// command from. Pinning installs to this path, rather than to the relative
// "./cmd/focus" that only exists inside this repository, so the generated
// workflow also runs in a consumer repo that merely has fixtures captured
// with this library.
const focusModulePath = "github.com/stellar-optics/stellar-focus/cmd/focus"

// defaultFocusVersion is the version a generated workflow installs when the
// caller does not name one. It is a Go pseudo-version selector, not a
// fixture concept, so it is safe to fall back on across bundles.
const defaultFocusVersion = "latest"

// sanitizeFocusVersion returns version for use in a `go install
// module@version` command, or defaultFocusVersion if version is empty or
// contains characters that have no place in a module version query (space,
// "@", or a line break), which would otherwise let an untrusted version
// string inject a second shell command into the generated workflow step.
func sanitizeFocusVersion(version string) string {
	version = strings.TrimSpace(version)
	if version == "" {
		return defaultFocusVersion
	}
	if strings.ContainsAny(version, " \t\r\n@") {
		return defaultFocusVersion
	}
	return version
}

// GenerateGitHubActionWorkflow returns a complete GitHub Actions workflow
// that verifies a captured bundle's fixtures on every push and on a
// schedule, across a matrix of Go versions and networks.
//
// The workflow checks out the repository, installs a pinned release of
// focus (go install already verifies the module's checksum against the
// checksum database before installing it), caches the Go module cache
// between runs, and runs `focus verify --drifted-only`, so a regression in
// a new release fails the run instead of silently drifting fixtures. A
// non-zero --rate or an explicit --rpc-url can be added through the
// FOCUS_* environment variables the command reads.
//
// version names the focus release to install, e.g. "v0.12.0"; an empty
// version, or one that is not a valid module version query, installs
// "latest" instead.
func GenerateGitHubActionWorkflow(bundle *Bundle, version string) string {
	networks := append([]string{}, defaultNetworks...)
	if bundle != nil && bundle.Network != "" && !hasString(networks, bundle.Network) {
		networks = append(networks, bundle.Network)
	}
	focusVersion := sanitizeFocusVersion(version)

	return fmt.Sprintf(`name: Verify Stellar fixtures

on:
  push:
    branches: ["main"]
  pull_request:
  schedule:
    - cron: "17 */6 * * *"
  workflow_dispatch:

permissions:
  contents: read

jobs:
  focus-verify:
    runs-on: ubuntu-latest
    strategy:
      fail-fast: false
      matrix:
        go-version: %s
        network: %s
    steps:
      - uses: actions/checkout@v4

      - name: Set up Go
        uses: actions/setup-go@v5
        with:
          go-version: ${{ matrix.go-version }}
          cache: true

      - name: Install focus
        run: go install %s@%s

      - name: Verify bundle fixtures against ${{ matrix.network }}
        run: focus verify --network ${{ matrix.network }} --drifted-only testdata/
        env:
          FOCUS_NETWORK: ${{ matrix.network }}
`, quotedStrings(defaultGoVersions), quotedStrings(networks), focusModulePath, focusVersion)
}

// VerifyWorkflowOptions configures a generated CI workflow that re-verifies
// fixtures on a schedule. The zero value is usable: every field has a
// default.
type VerifyWorkflowOptions struct {
	// Schedule is a five-field cron expression. Empty uses DefaultVerifySchedule.
	Schedule string
	// Paths are the files, directories or patterns focus verify checks.
	// Empty uses testdata.
	Paths []string
	// Network is the network the fixtures are verified against. Empty uses
	// testnet.
	Network string
	// FocusVersion is the module version of focus the workflow installs: a
	// release tag such as v1.2.3, or "latest". Empty uses "latest".
	FocusVersion string
	// Generator names what produced the file, in its "Code generated by"
	// line. Empty uses "focus gen ci".
	Generator string
	// Header is extra comment text placed under the "Code generated" line,
	// one entry per line — the command that regenerates the file, say.
	Header []string
}

// DefaultVerifySchedule is when a generated verification workflow runs when
// no schedule is given: Mondays at 06:00 UTC.
const DefaultVerifySchedule = "0 6 * * 1"

// FocusModulePath is the module a generated workflow installs focus from.
const FocusModulePath = "github.com/stellar-optics/stellar-focus"

// CIWorkflowGenerator renders a verification workflow for one CI provider.
type CIWorkflowGenerator func(opts VerifyWorkflowOptions) ([]byte, error)

// ciProviders maps a provider name to its generator. GitHub Actions is the
// only one so far; GitLab CI and others slot in here without changing the
// CLI.
var ciProviders = map[string]CIWorkflowGenerator{
	"github": generateGitHubVerifyWorkflow,
}

// CIProviders returns the provider names GenerateVerifyWorkflow accepts,
// sorted.
func CIProviders() []string {
	names := make([]string, 0, len(ciProviders))
	for name := range ciProviders {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// GenerateVerifyWorkflow renders a deterministic CI workflow for provider
// that installs focus and re-verifies fixtures on a schedule.
//
// The same options always render the same bytes, so a generated file can be
// checked into a repository and compared against a fresh rendering in CI.
func GenerateVerifyWorkflow(provider string, opts VerifyWorkflowOptions) ([]byte, error) {
	generate, ok := ciProviders[provider]
	if !ok {
		return nil, fmt.Errorf("unknown CI provider %q; use one of %s", provider, strings.Join(CIProviders(), ", "))
	}
	resolved, err := resolveVerifyWorkflowOptions(opts)
	if err != nil {
		return nil, err
	}
	return generate(resolved)
}

var (
	cronField      = regexp.MustCompile(`^[0-9A-Za-z*/,?-]+$`)
	networkName    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	moduleVersion  = regexp.MustCompile(`^(latest|v[0-9]+\.[0-9]+\.[0-9]+[0-9A-Za-z.+-]*)$`)
	unsafeYAMLText = "\r\n\x00"
)

// resolveVerifyWorkflowOptions applies the defaults and rejects values that
// could not be written into a workflow safely.
func resolveVerifyWorkflowOptions(opts VerifyWorkflowOptions) (VerifyWorkflowOptions, error) {
	if opts.Schedule == "" {
		opts.Schedule = DefaultVerifySchedule
	}
	fields := strings.Fields(opts.Schedule)
	if len(fields) != 5 {
		return opts, fmt.Errorf("schedule %q is not a five-field cron expression", opts.Schedule)
	}
	for _, field := range fields {
		if !cronField.MatchString(field) {
			return opts, fmt.Errorf("schedule %q has an invalid field %q", opts.Schedule, field)
		}
	}
	opts.Schedule = strings.Join(fields, " ")

	if len(opts.Paths) == 0 {
		opts.Paths = []string{"testdata"}
	}
	for _, path := range opts.Paths {
		if strings.TrimSpace(path) == "" || strings.ContainsAny(path, unsafeYAMLText) {
			return opts, fmt.Errorf("fixture path %q must be non-empty and on one line", path)
		}
		if strings.HasPrefix(path, "-") {
			return opts, fmt.Errorf("fixture path %q would be read as a flag", path)
		}
	}

	if opts.Network == "" {
		opts.Network = NetworkTestnet
	}
	if !networkName.MatchString(opts.Network) {
		return opts, fmt.Errorf("network %q is not a valid network name", opts.Network)
	}

	if opts.FocusVersion == "" {
		opts.FocusVersion = "latest"
	}
	if !moduleVersion.MatchString(opts.FocusVersion) {
		return opts, fmt.Errorf("focus version %q is neither a release tag such as v1.2.3 nor \"latest\"", opts.FocusVersion)
	}

	if opts.Generator == "" {
		opts.Generator = "focus gen ci"
	}
	for _, line := range append([]string{opts.Generator}, opts.Header...) {
		if strings.ContainsAny(line, unsafeYAMLText) {
			return opts, fmt.Errorf("header line %q must be on one line", line)
		}
	}
	return opts, nil
}

// Actions a generated GitHub workflow uses, pinned by commit SHA so the
// workflow runs exactly the code that was reviewed, whatever happens to the
// tag later. The comment beside each pin names the release it is.
const (
	githubCheckoutAction       = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1"
	githubSetupGoAction        = "actions/setup-go@d8cbb8045d7f43706b9177cceb36c1f91a6644d5 # v7.1.0"
	githubCacheRestoreAction   = "actions/cache/restore@55cc8345863c7cc4c66a329aec7e433d2d1c52a9 # v6.1.0"
	githubCacheSaveAction      = "actions/cache/save@55cc8345863c7cc4c66a329aec7e433d2d1c52a9 # v6.1.0"
	githubUploadArtifactAction = "actions/upload-artifact@cf430e030ddbb5b0abf93d22962f4752f3646cd9 # v7.0.2"
)

// githubVerifyWorkflow is the GitHub Actions workflow template. It uses [[ ]]
// delimiters so the ${{ }} expressions GitHub evaluates pass through as they
// are.
const githubVerifyWorkflow = `# Code generated by [[.Generator]]; DO NOT EDIT.
[[- range .Header]]
#[[if .]] [[.]][[end]]
[[- end]]

name: Verify Stellar fixtures

on:
  schedule:
    - cron: [[quote .Schedule]]
  workflow_dispatch:

permissions:
  contents: read

concurrency:
  group: focus-verify-${{ github.ref }}
  cancel-in-progress: true

jobs:
  verify:
    name: Verify fixtures against [[.Network]]
    runs-on: ubuntu-latest
    timeout-minutes: 30
    steps:
      - name: Check out the repository
        uses: [[.Checkout]]
        with:
          persist-credentials: false

      - name: Set up Go
        uses: [[.SetupGo]]
        with:
          go-version: stable
          cache: false

      - name: Install focus
        run: go install [[.Module]]/cmd/focus@[[.FocusVersion]]

      # The verify cache records what each fixture's last check found, so a
      # run can tell new drift from old and --drifted-only has something to
      # read. It is a speed-up, never a source of truth.
      - name: Restore the verify cache
        uses: [[.CacheRestore]]
        with:
          path: .focus/verify-cache.json
          key: focus-verify-${{ runner.os }}-${{ github.run_id }}-${{ github.run_attempt }}
          restore-keys: |
            focus-verify-${{ runner.os }}-

      - name: Verify fixtures
        run: |
          focus verify [[.PathArgs]] --network [[.Network]] --format junit --output focus-junit.xml

      - name: Save the verify cache
        if: always()
        uses: [[.CacheSave]]
        with:
          path: .focus/verify-cache.json
          key: focus-verify-${{ runner.os }}-${{ github.run_id }}-${{ github.run_attempt }}

      - name: Summarize the verification
        if: always()
        run: |
          if [ ! -f focus-junit.xml ]; then
            echo "focus verify wrote no report" >> "$GITHUB_STEP_SUMMARY"
            exit 0
          fi
          suite="$(grep -m1 -o '<testsuite [^>]*>' focus-junit.xml || true)"
          count() { printf '%s' "$suite" | sed -n "s/.* $1=\"\([0-9]*\)\".*/\1/p"; }
          {
            echo "### focus verify ([[.Network]])"
            echo ""
            echo "| fixtures | drifted | errored | skipped |"
            echo "| --- | --- | --- | --- |"
            echo "| $(count tests) | $(count failures) | $(count errors) | $(count skipped) |"
          } >> "$GITHUB_STEP_SUMMARY"

      - name: Upload the JUnit report
        if: always()
        uses: [[.UploadArtifact]]
        with:
          name: focus-junit
          path: focus-junit.xml
          if-no-files-found: ignore
`

// generateGitHubVerifyWorkflow renders the GitHub Actions workflow.
func generateGitHubVerifyWorkflow(opts VerifyWorkflowOptions) ([]byte, error) {
	tmpl, err := template.New("github").
		Delims("[[", "]]").
		Funcs(template.FuncMap{"quote": strconv.Quote}).
		Parse(githubVerifyWorkflow)
	if err != nil {
		return nil, fmt.Errorf("parsing the GitHub workflow template: %w", err)
	}

	args := make([]string, len(opts.Paths))
	for i, path := range opts.Paths {
		args[i] = shellQuote(path)
	}

	var buf bytes.Buffer
	err = tmpl.Execute(&buf, map[string]any{
		"Generator":      opts.Generator,
		"Header":         opts.Header,
		"Schedule":       opts.Schedule,
		"Network":        opts.Network,
		"FocusVersion":   opts.FocusVersion,
		"Module":         FocusModulePath,
		"PathArgs":       strings.Join(args, " "),
		"Checkout":       githubCheckoutAction,
		"SetupGo":        githubSetupGoAction,
		"CacheRestore":   githubCacheRestoreAction,
		"CacheSave":      githubCacheSaveAction,
		"UploadArtifact": githubUploadArtifactAction,
	})
	if err != nil {
		return nil, fmt.Errorf("rendering the GitHub workflow: %w", err)
	}
	return buf.Bytes(), nil
}

// shellQuote quotes s for a POSIX shell, so a path with spaces or shell
// metacharacters reaches focus verify as one literal argument.
func shellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_./-") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
