package cli

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// newMigrateCmd builds `focus migrate`: the upgrade path for fixtures
// written in an older golden-file format version (see the format versioning
// policy documented on golden.FormatVersion and in versioning.go).
//
// Running `focus migrate` is normally optional — a reader already accepts the
// one version back (N-1) with a warning — but it is required once a fixture
// falls further behind than that, and it is the tidy way to clear the
// warning even inside the N-1 window.
func newMigrateCmd(stdout, stderr io.Writer) *cobra.Command {
	var dryRun bool

	cmd := &cobra.Command{
		Use:   "migrate [paths...]",
		Short: "Upgrade golden fixtures to the current format version",
		Long: `Rewrite every fixture under the given paths to focus's current golden
file format version, applying the registered migrations in order.

Migrating is idempotent: a fixture already at the current version is left
untouched, so running this over a directory where only some fixtures are
stale is always safe, and running it twice does nothing the second time.

With no paths, testdata is migrated. Pass --dry-run to see what would change
without writing anything.`,
		Example: `  focus migrate testdata/
  focus migrate --dry-run testdata/`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			paths := args
			if len(paths) == 0 {
				paths = []string{"testdata"}
			}
			return runMigrate(paths, dryRun, stdout, stderr)
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "report what would change without writing any file")
	return cmd
}

// runMigrate migrates every fixture collectFixtures finds under paths,
// reporting one line per fixture and a summary at the end.
func runMigrate(paths []string, dryRun bool, stdout, stderr io.Writer) error {
	files, err := collectFixtures(paths)
	if err != nil {
		return err
	}
	if len(files) == 0 {
		fmt.Fprintln(stdout, "no fixtures found")
		return nil
	}

	var migrated, current, failed int
	for _, path := range files {
		f, err := golden.Load(path)
		if err != nil {
			failed++
			fmt.Fprintf(stderr, "%s: %v\n", path, err)
			continue
		}

		before := f.Format
		changed, err := golden.MigrateFixture(f)
		if err != nil {
			failed++
			fmt.Fprintf(stderr, "%s: %v\n", path, err)
			continue
		}
		if !changed {
			current++
			continue
		}

		migrated++
		if dryRun {
			fmt.Fprintf(stdout, "%s: would migrate %s -> %s\n", path, formatLabel(before), f.Format)
			continue
		}
		if err := golden.Save(path, f); err != nil {
			failed++
			fmt.Fprintf(stderr, "%s: writing migrated fixture: %v\n", path, err)
			continue
		}
		fmt.Fprintf(stdout, "%s: migrated %s -> %s\n", path, formatLabel(before), f.Format)
	}

	verb := "migrated"
	if dryRun {
		verb = "would migrate"
	}
	fmt.Fprintf(stdout, "\n%d fixture(s): %d %s, %d already current, %d failed\n",
		len(files), migrated, verb, current, failed)

	if failed > 0 {
		return fmt.Errorf("%d fixture(s) could not be migrated", failed)
	}
	return nil
}

// formatLabel names a format version for display, since the legacy
// pre-versioning version is the empty string.
func formatLabel(format string) string {
	if format == "" {
		return "(pre-versioning)"
	}
	return format
}
