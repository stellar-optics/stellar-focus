package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// newDiffCmd builds `focus diff`: a semantic comparison of two golden
// fixtures, or two directories of them, over their decoded XDR trees rather
// than raw bytes or formatted JSON/YAML.
//
// A byte diff of a fixture shows every field that moved when a capture was
// re-run even when nothing meaningful changed — field order, a container
// renamed, a key re-indented. This walks the decoded trees the way `focus
// golden resolve` already does for a single pending update, and reports only
// the paths that actually differ.
func newDiffCmd(stdout io.Writer) *cobra.Command {
	var (
		jsonOut     bool
		ignorePaths []string
	)

	cmd := &cobra.Command{
		Use:   "diff <left> <right>",
		Short: "Semantically compare two fixtures or two directories of fixtures",
		Long: `Compare left and right, each a single golden fixture file or a directory of
them, over their decoded XDR trees.

When both are directories, fixtures are matched by file name (ignoring any
compression suffix); a fixture present on only one side is reported as
added or removed. Pass --ignore-path one or more times to drop differences
whose path contains the given substring, for volatile fields such as
timestamps or sequence numbers that a reviewer does not want to see on every
refresh.

Exit code 0 means no (unignored) differences; exit code 2 means at least one
was found, so the command can gate CI. Any other failure (an unreadable file,
for instance) exits 1.`,
		Example: `  focus diff testdata/payment.golden.json updates/payment.golden.json
  focus diff testdata/ updates/ --ignore-path Decoded.V1.Tx.SeqNum
  focus diff testdata/ updates/ --json`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runDiff(args[0], args[1], jsonOut, ignorePaths, stdout)
		},
	}
	cmd.Flags().BoolVar(&jsonOut, "json", false, "report differences as structured JSON instead of text")
	cmd.Flags().StringSliceVar(&ignorePaths, "ignore-path", nil,
		"drop differences whose path contains this substring (repeatable)")
	return cmd
}

// fixtureDiff is one fixture pair's comparison, used for both the human and
// the JSON report.
type fixtureDiff struct {
	// Name is the fixture's file name, with any compression suffix removed.
	Name string `json:"name"`
	// Status is "added", "removed" or "changed"; a fixture identical on both
	// sides is omitted from the report entirely.
	Status string `json:"status"`
	// Changes lists the differing paths, present only when Status is
	// "changed".
	Changes []diffChange `json:"changes,omitempty"`
}

// diffChange is one differing path within a fixture, in the same shape as
// lens.Change but with json tags and without the typed Before/After values
// lens keeps for in-process callers.
type diffChange struct {
	Path   string `json:"path"`
	Op     string `json:"op"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

// runDiff compares left and right and writes the report, returning an
// *exitError carrying ExitDrift when a difference was found and nil
// otherwise, matching the convention `focus verify` uses.
func runDiff(left, right string, jsonOut bool, ignorePaths []string, stdout io.Writer) error {
	pairs, err := diffPairs(left, right)
	if err != nil {
		return err
	}

	var reports []fixtureDiff
	for _, p := range pairs {
		report, err := diffOnePair(p, ignorePaths)
		if err != nil {
			return err
		}
		if report != nil {
			reports = append(reports, *report)
		}
	}
	sort.Slice(reports, func(i, j int) bool { return reports[i].Name < reports[j].Name })

	if jsonOut {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(reports); err != nil {
			return failureErrorf("encoding diff as JSON: %v", err)
		}
	} else {
		printDiffText(stdout, reports)
	}

	if len(reports) > 0 {
		return driftErrorf("%d fixture(s) differ", len(reports))
	}
	return nil
}

// printDiffText writes the human-readable report.
func printDiffText(stdout io.Writer, reports []fixtureDiff) {
	if len(reports) == 0 {
		fmt.Fprintln(stdout, "no differences")
		return
	}
	for _, r := range reports {
		switch r.Status {
		case "added":
			fmt.Fprintf(stdout, "+ %s (only on the right)\n", r.Name)
		case "removed":
			fmt.Fprintf(stdout, "- %s (only on the left)\n", r.Name)
		default:
			fmt.Fprintf(stdout, "~ %s\n", r.Name)
			for _, c := range r.Changes {
				switch c.Op {
				case "added":
					fmt.Fprintf(stdout, "    + %s = %s\n", c.Path, c.After)
				case "removed":
					fmt.Fprintf(stdout, "    - %s = %s\n", c.Path, c.Before)
				default:
					fmt.Fprintf(stdout, "    ~ %s: %s -> %s\n", c.Path, c.Before, c.After)
				}
			}
		}
	}
	fmt.Fprintf(stdout, "\n%d fixture(s) differ\n", len(reports))
}

// fixturePair names one fixture to compare: its key (filename with any
// compression suffix stripped), and its path on each side, empty when
// absent from that side.
type fixturePair struct {
	name        string
	left, right string
}

// diffPairs resolves left and right into the fixture pairs to compare. Two
// files make one pair; two directories are matched by file name.
func diffPairs(left, right string) ([]fixturePair, error) {
	leftInfo, err := os.Stat(left)
	if err != nil {
		return nil, failureErrorf("reading %s: %v", left, err)
	}
	rightInfo, err := os.Stat(right)
	if err != nil {
		return nil, failureErrorf("reading %s: %v", right, err)
	}

	if !leftInfo.IsDir() && !rightInfo.IsDir() {
		return []fixturePair{{name: diffFixtureKey(left), left: left, right: right}}, nil
	}
	if leftInfo.IsDir() != rightInfo.IsDir() {
		return nil, usageErrorf("%s and %s must both be files or both be directories", left, right)
	}

	leftFiles, err := collectFixtures([]string{left})
	if err != nil {
		return nil, err
	}
	rightFiles, err := collectFixtures([]string{right})
	if err != nil {
		return nil, err
	}

	byName := map[string]*fixturePair{}
	order := []string{}
	for _, f := range leftFiles {
		key := diffFixtureKey(f)
		byName[key] = &fixturePair{name: key, left: f}
		order = append(order, key)
	}
	for _, f := range rightFiles {
		key := diffFixtureKey(f)
		if p, ok := byName[key]; ok {
			p.right = f
			continue
		}
		byName[key] = &fixturePair{name: key, right: f}
		order = append(order, key)
	}

	out := make([]fixturePair, 0, len(order))
	for _, key := range order {
		out = append(out, *byName[key])
	}
	return out, nil
}

// diffFixtureKey is the name a left and a right fixture share, with the
// compression suffix erased, so a fixture compressed on only one side still
// matches its counterpart.
func diffFixtureKey(path string) string {
	return golden.TrimCompressionSuffix(baseName(path))
}

func baseName(path string) string {
	path = strings.ReplaceAll(path, "\\", "/")
	if i := strings.LastIndexByte(path, '/'); i >= 0 {
		return path[i+1:]
	}
	return path
}

// diffOnePair compares one fixture pair, returning nil when the pair has no
// unignored differences.
func diffOnePair(p fixturePair, ignorePaths []string) (*fixtureDiff, error) {
	switch {
	case p.left == "":
		return &fixtureDiff{Name: p.name, Status: "added"}, nil
	case p.right == "":
		return &fixtureDiff{Name: p.name, Status: "removed"}, nil
	}

	leftFixture, err := golden.Load(p.left)
	if err != nil {
		return nil, failureErrorf("%s: %v", p.left, err)
	}
	rightFixture, err := golden.Load(p.right)
	if err != nil {
		return nil, failureErrorf("%s: %v", p.right, err)
	}

	typeName := leftFixture.Type
	if typeName == "" {
		typeName = rightFixture.Type
	}
	result, err := lens.DiffBase64(leftFixture.XDR, rightFixture.XDR, typeName)
	if err != nil {
		return nil, failureErrorf("%s vs %s: %v", p.left, p.right, err)
	}

	changes := make([]diffChange, 0, len(result.Changes))
	for _, c := range result.Changes {
		if matchesAnyIgnore(c.Path, ignorePaths) {
			continue
		}
		changes = append(changes, diffChange{
			Path:   c.Path,
			Op:     c.Op.String(),
			Before: changeValue(c.Before, c.BeforeNote),
			After:  changeValue(c.After, c.AfterNote),
		})
	}
	if len(changes) == 0 {
		return nil, nil
	}
	return &fixtureDiff{Name: p.name, Status: "changed", Changes: changes}, nil
}

func changeValue(v any, note string) string {
	if v == nil {
		return note
	}
	s := fmt.Sprintf("%v", v)
	if note != "" {
		return s + " (" + note + ")"
	}
	return s
}

// matchesAnyIgnore reports whether path contains any of the ignore
// substrings.
func matchesAnyIgnore(path string, ignorePaths []string) bool {
	for _, ignore := range ignorePaths {
		if ignore != "" && strings.Contains(path, ignore) {
			return true
		}
	}
	return false
}
