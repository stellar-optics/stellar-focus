package cli

// The init command: scaffold a new project's fixture layout.
//
// A new user copies this structure from examples/ by hand today. init
// writes the pieces that structure always needs — a fixtures directory, a
// .focusignore, and a sample test — so the first run is "edit the sample"
// rather than "assemble it from documentation".

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
)

// initFile is one file (or directory, when content is "") init can create.
type initFile struct {
	// path is relative to the working directory init runs in.
	path string
	// content is the file's contents. Empty marks a directory.
	content string
}

// scaffoldFixturesDir, scaffoldFocusignore, scaffoldExampleTest and
// scaffoldCIWorkflow name the files init writes, in the order it reports
// them, so output and behaviour stay in step with each other.
const (
	scaffoldFixturesDir  = "testdata/fixtures"
	scaffoldFocusignore  = ".focusignore"
	scaffoldExampleTest  = "focus_example_test.go"
	scaffoldCIWorkflow   = ".github/workflows/focus-verify.yml"
	scaffoldKeepFileName = ".gitkeep"
)

func newInitCmd(stdout io.Writer) *cobra.Command {
	var (
		dryRun     bool
		withCI     bool
		modulePath string
	)
	cmd := &cobra.Command{
		Use:   "init",
		Short: "Scaffold a fixtures directory, config, and an example test",
		Long: `Set up a new project to use focus, without copying structure from examples/
by hand.

init writes:

  - testdata/fixtures/     an empty directory for golden fixtures
  - .focusignore           patterns focus lint and focus verify skip
  - focus_example_test.go  a runnable sample test using focus.TestAccount
                           and focus.AssertSucceeded

and, with --ci, a GitHub Actions workflow that runs "focus verify" on
every push.

Running init twice is safe: a file or directory that already exists is
left untouched and reported as skipped, never overwritten. --dry-run prints
what would be created without writing anything.`,
		Example: `  focus init
  focus init --dry-run
  focus init --ci`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runInit(stdout, dryRun, withCI, modulePath)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "print what would be created without writing anything")
	cmd.Flags().BoolVar(&withCI, "ci", false, "also scaffold a GitHub Actions workflow running focus verify")
	cmd.Flags().StringVar(&modulePath, "module", "", "this project's Go module path, for the example test's import "+
		"(defaults to reading go.mod in the working directory)")
	return cmd
}

func runInit(stdout io.Writer, dryRun, withCI bool, modulePath string) error {
	if modulePath == "" {
		modulePath = detectModulePath()
	}

	files := scaffoldFiles(modulePath, withCI)

	for _, f := range files {
		exists, err := pathExists(f.path)
		if err != nil {
			return failureErrorf("checking %s: %v", f.path, err)
		}
		if exists {
			fmt.Fprintf(stdout, "skip   %s (already exists)\n", f.path)
			continue
		}
		if dryRun {
			fmt.Fprintf(stdout, "create %s (dry run)\n", f.path)
			continue
		}
		if err := writeScaffoldFile(f); err != nil {
			return failureErrorf("writing %s: %v", f.path, err)
		}
		fmt.Fprintf(stdout, "create %s\n", f.path)
	}
	return nil
}

// scaffoldFiles lists everything init can write, in the order it writes
// them. modulePath is substituted into the example test's import; withCI
// adds the workflow file.
func scaffoldFiles(modulePath string, withCI bool) []initFile {
	files := []initFile{
		{path: filepath.Join(scaffoldFixturesDir, scaffoldKeepFileName), content: fixturesKeepContent},
		{path: scaffoldFocusignore, content: focusignoreContent},
		{path: scaffoldExampleTest, content: exampleTestContent(modulePath)},
	}
	if withCI {
		files = append(files, initFile{path: scaffoldCIWorkflow, content: ciWorkflowContent})
	}
	return files
}

// pathExists reports whether path already exists, as a file or a directory.
func pathExists(path string) (bool, error) {
	_, err := os.Stat(path)
	if err == nil {
		return true, nil
	}
	if os.IsNotExist(err) {
		return false, nil
	}
	return false, err
}

// writeScaffoldFile creates f's parent directories and writes its content.
func writeScaffoldFile(f initFile) error {
	if dir := filepath.Dir(f.path); dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return os.WriteFile(f.path, []byte(f.content), 0o644)
}

// detectModulePath reads the module path from go.mod in the working
// directory, falling back to a placeholder when none is found — init still
// writes a usable (if not immediately compilable) example rather than
// failing the whole command over one cosmetic detail.
func detectModulePath() string {
	const fallback = "example.com/yourmodule"

	data, err := os.ReadFile("go.mod")
	if err != nil {
		return fallback
	}
	const prefix = "module "
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if after, ok := strings.CutPrefix(line, prefix); ok {
			return strings.TrimSpace(after)
		}
	}
	return fallback
}
