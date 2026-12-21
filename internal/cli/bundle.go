package cli

// focus bundle: capture and verify multi-transaction bundles.
//
// A bundle is a set of transactions captured together — a setup followed by
// the payment that depends on it, say — with a manifest naming every member.
// The library has done this for a while (capture.GatherBundle and
// capture.VerifyBundle); these commands put it on the command line, with the
// same output formats and exit codes as focus verify, so a bundle drops into
// the same CI step.

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func newBundleCmd(cfg *config, stdout, stderr io.Writer) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "bundle",
		Short: "Capture and verify multi-transaction fixture bundles",
		Long: `Capture several transactions as one coordinated bundle, and verify it.

A bundle is a manifest (<name>.bundle.json) plus one fixture per captured
record of each transaction, named <name>_tx01_envelope.golden.json and so on,
in the order the transactions were given.`,
	}
	cmd.AddCommand(newBundleCaptureCmd(cfg, stdout, stderr), newBundleVerifyCmd(cfg, stdout, stderr))
	return cmd
}

func newBundleCaptureCmd(cfg *config, stdout, stderr io.Writer) *cobra.Command {
	var (
		fromFile, outDir, description string
		force, resume                 bool
	)
	cmd := &cobra.Command{
		Use:   "capture <name> [hash...]",
		Short: "Capture transactions as one all-or-nothing bundle",
		Long: `Capture the given transactions, in order, as one bundle named <name>.

Every transaction is fetched before anything is written, so a hash the
network does not have, or an endpoint that fails halfway, leaves the output
directory exactly as it was. The manifest is written last.

Hashes are given as arguments, or read from a file with --from-file: one hash
per line, blank lines and lines starting with "#" ignored, "-" for standard
input. Both may be combined; file hashes follow the arguments.

A long bundle records each fetched transaction in a checkpoint under .focus
as it goes. If the capture is interrupted, run the same command again with
--resume: transactions already fetched are read from the checkpoint rather
than fetched again, and nothing is written until the whole set is in hand.
The checkpoint is removed once the bundle is written.`,
		Example: `  focus bundle capture account-flow <setup-hash> <payment-hash> --out testdata/account-flow
  focus bundle capture swaps --from-file swaps.txt --out testdata/swaps --network mainnet
  focus bundle capture swaps --from-file swaps.txt --out testdata/swaps --resume
  focus bundle capture offline <hash> --file-source captures/ --out testdata/offline`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := args[0]
			if name == "" || strings.ContainsAny(name, `/\`) {
				return usageErrorf("bundle name %q must be a plain file name prefix", name)
			}
			hashes := append([]string(nil), args[1:]...)
			if fromFile != "" {
				entries, err := readBatchEntries(fromFile, stdin)
				if err != nil {
					return usageErrorf("%v", err)
				}
				for _, e := range entries {
					hashes = append(hashes, e.hash)
				}
			}
			if len(hashes) == 0 {
				return usageErrorf("a bundle needs at least one transaction hash, as an argument or with --from-file")
			}

			src, err := openSource(cfg)
			if err != nil {
				return err
			}
			if err := os.MkdirAll(outDir, 0o755); err != nil {
				return failureErrorf("creating %s: %v", outDir, err)
			}

			req := capture.BundleRequest{
				Hashes:      hashes,
				Description: description,
				Prefix:      name,
				Force:       force,
				Checkpoint:  capture.BundleCheckpointPath(name, hashes),
			}
			if !resume {
				// A fresh capture never reuses what an earlier, abandoned
				// one fetched: the chain may have moved since.
				if err := os.Remove(req.Checkpoint); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return failureErrorf("clearing the old checkpoint: %v", err)
				}
			} else if n, err := capture.BundleCheckpointed(req); err == nil && n > 0 {
				fmt.Fprintf(stdout, "resuming: %d of %d transaction(s) already fetched\n", n, len(hashes))
			}

			bundle, written, err := capture.GatherBundle(cmd.Context(), src, req, outDir, now())
			if err != nil {
				if len(written) > 0 {
					fmt.Fprintf(stderr, "wrote %d file(s) before the failure:\n", len(written))
					for _, p := range written {
						fmt.Fprintf(stderr, "  %s\n", p)
					}
				}
				hint := ""
				if _, statErr := os.Stat(req.Checkpoint); statErr == nil {
					hint = " (run again with --resume to pick up where it stopped)"
				}
				return failureErrorf("capturing bundle %s: %v%s", name, err, hint)
			}
			for _, p := range written {
				fmt.Fprintf(stdout, "wrote %s\n", p)
			}
			fmt.Fprintf(stdout, "bundle %s: %d transaction(s), %d member(s)\n",
				name, len(hashes), len(bundle.Members))
			return nil
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&fromFile, "from-file", "", `read transaction hashes from a file, one per line ("-" for stdin)`)
	flags.StringVarP(&outDir, "out", "o", "testdata", "directory to write the bundle to")
	flags.StringVar(&description, "description", "", "description recorded in the manifest")
	flags.BoolVar(&force, "force", false, "overwrite member fixtures that already exist")
	flags.BoolVar(&resume, "resume", false, "resume an interrupted capture from its checkpoint")
	return cmd
}

func newBundleVerifyCmd(cfg *config, stdout, stderr io.Writer) *cobra.Command {
	var format, output string
	var noSummary bool
	cmd := &cobra.Command{
		Use:   "verify <manifest...>",
		Short: "Check every member of a bundle against the chain",
		Long: `Re-fetch every member of each bundle and report any that no longer match.

A member the manifest lists but whose fixture is missing is reported as an
error: a bundle with a hole in it is not a bundle that passes. A directory
may be given in place of a manifest, and every *.bundle.json beneath it is
verified.

The output formats and exit status are those of focus verify: text, json,
junit, tap or github, with --output to write the report to a file, and a
GITHUB_STEP_SUMMARY table unless --no-summary is given; 0 when every member
matches, 2 when one has drifted, 1 when one could not be checked.`,
		Example: `  focus bundle verify testdata/account-flow/account-flow.bundle.json
  focus bundle verify testdata/ --format junit --output bundles.xml`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validVerifyFormat(format); err != nil {
				return err
			}
			if output != "" && format == formatText {
				return usageErrorf("--output needs --format json, junit or tap")
			}
			machine := format != formatText
			report, runErr := verifyBundles(cmd, cfg, stdout, stderr, args, machine)
			return emitVerifyReport(format, output, noSummary, stdout, report, runErr)
		},
	}
	cmd.Flags().StringVar(&format, "format", formatText, "output format: text, json, junit, tap or github")
	cmd.Flags().StringVar(&output, "output", "", "write the report to this file instead of standard output")
	cmd.Flags().BoolVar(&noSummary, "no-summary", false,
		"do not append a Markdown summary to GITHUB_STEP_SUMMARY")
	return cmd
}

// verifyBundles checks every member of every manifest named by args.
func verifyBundles(
	cmd *cobra.Command,
	cfg *config,
	stdout, stderr io.Writer,
	args []string,
	machine bool,
) (*VerifyReport, error) {
	report := &VerifyReport{Results: []VerifyItemResult{}}

	manifests, err := collectManifests(args)
	if err != nil {
		return report, failureErrorf("%v", err)
	}
	if len(manifests) == 0 {
		return report, failureErrorf("no bundle manifest found in %s", strings.Join(args, ", "))
	}

	src, err := openSource(cfg)
	if err != nil {
		return report, err
	}
	cache := loadVerifyCache(cfg.verifyCachePath())

	var checks []fixtureCheck
	for _, manifest := range manifests {
		bundle, err := capture.LoadBundle(manifest)
		if err != nil {
			checks = append(checks, erroredCheck(manifest, err, stderr))
			continue
		}
		dir := filepath.Dir(manifest)
		results := capture.VerifyBundle(cmd.Context(), src, dir, bundle)
		for i, res := range results {
			member := bundle.Members[i]
			path := filepath.Join(dir, member.Name)
			f, loadErr := golden.Load(path)
			if loadErr != nil {
				checks = append(checks, erroredCheck(path,
					fmt.Errorf("missing or unreadable bundle member of %s: %w", manifest, loadErr), stderr))
				continue
			}
			if f.Captured != nil && member.TxHash != "" && f.Captured.TxHash != member.TxHash {
				checks = append(checks, erroredCheck(path,
					fmt.Errorf("member records transaction %s, but %s lists %s",
						f.Captured.TxHash, manifest, member.TxHash), stderr))
				continue
			}
			ch := fixtureCheck{item: VerifyItemResult{Path: path, Type: f.Type}, fixture: f}
			classifyResult(cmd.Context(), cfg, src, &ch, f, res, stdout, stderr)
			checks = append(checks, ch)
		}
	}
	return reportChecks(cfg, src, cache, checks, machine, stdout, stderr, report)
}

// erroredCheck is a check that could not be made, reported as an error.
func erroredCheck(path string, err error, stderr io.Writer) fixtureCheck {
	return fixtureCheck{
		item:    VerifyItemResult{Path: path, Status: statusErrored, Error: err.Error()},
		line:    fmt.Sprintf("%-40s ERROR   %v\n", path, err),
		target:  stderr,
		counted: true,
	}
}

// collectManifests expands manifest files and directories into the list of
// bundle manifests, sorted within each directory.
func collectManifests(args []string) ([]string, error) {
	var out []string
	for _, arg := range args {
		info, err := os.Stat(arg)
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", arg, err)
		}
		if !info.IsDir() {
			out = append(out, arg)
			continue
		}
		found, err := manifestsUnder(arg)
		if err != nil {
			return nil, err
		}
		out = append(out, found...)
	}
	return out, nil
}

// manifestsUnder finds every bundle manifest beneath dir, skipping hidden
// directories as fixture collection does.
func manifestsUnder(dir string) ([]string, error) {
	var out []string
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return fmt.Errorf("walking %s: %w", path, walkErr)
		}
		if entry.IsDir() {
			if path != dir && isHidden(entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(entry.Name(), capture.BundleSuffix) {
			out = append(out, path)
		}
		return nil
	})
	return out, err
}

// bundleGaps lets focus verify recognise bundles: every manifest beneath a
// directory it was given is read, and a member the manifest lists but the
// directory does not hold is reported as an error. The members that are
// present are fixtures like any other, and are checked as such.
func bundleGaps(args []string, stderr io.Writer) []fixtureCheck {
	var gaps []fixtureCheck
	for _, arg := range args {
		info, err := os.Stat(arg)
		if err != nil || !info.IsDir() {
			continue
		}
		manifests, err := manifestsUnder(arg)
		if err != nil {
			continue
		}
		for _, manifest := range manifests {
			bundle, err := capture.LoadBundle(manifest)
			if err != nil {
				gaps = append(gaps, erroredCheck(manifest, err, stderr))
				continue
			}
			for _, member := range bundle.Members {
				path := filepath.Join(filepath.Dir(manifest), member.Name)
				if _, err := os.Stat(path); err != nil {
					gaps = append(gaps, erroredCheck(path,
						fmt.Errorf("bundle %s lists this member, but it is missing", manifest), stderr))
				}
			}
		}
	}
	return gaps
}
