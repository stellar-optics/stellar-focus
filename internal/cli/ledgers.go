package cli

// The ledger capture subcommands: focus capture ledger-header and focus
// capture ledgers.
//
// The library has captured ledger headers and ranges for a while; these
// commands are how a fixture for the ledger assertions (AssertLedgerHeader,
// AssertFeePool, AssertLedgerCloseMetaProtocol and the rest) gets made
// without writing a Go program to call it.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
)

// keyLedgerRate stores --rate for focus capture ledgers. It is a key of its
// own because focus capture tx --rate is a different flag, and one key bound
// to two flags would read only the last one bound.
const keyLedgerRate = "ledger-rate"

// openLedgerSource builds the source a ledger capture reads from, and the
// primary source behind any history-archive fallback.
//
// No passphrase binding is needed: a ledger header is not signed under a
// network passphrase the way a transaction is.
func openLedgerSource(cfg *config) (src, primary capture.Source, err error) {
	endpoint, err := cfg.endpoint()
	if err != nil {
		return nil, nil, usageErrorf("%v", err)
	}
	currentRetryConfig = cfg.retryConfig()
	primary = newSource(cfg.source(), cfg.network(), endpoint, cfg.timeout())
	src = primary
	if url := cfg.archiveURL(); url != "" {
		archive := capture.NewArchivalSource(cfg.network(), url, cfg.timeout())
		src = capture.NewFallbackSource(primary, archive)
	}
	return src, primary, nil
}

// checkRetention fails a ledger capture the source cannot serve, before any
// ledger is fetched. With --archive-url the archive serves what RPC no
// longer keeps, so the window does not apply.
func checkRetention(ctx context.Context, cfg *config, primary capture.Source, start, end uint32) error {
	if cfg.archiveURL() != "" {
		return nil
	}
	if err := capture.CheckLedgerRetention(ctx, primary, start, end); err != nil {
		return failureErrorf("%v", err)
	}
	return nil
}

// notFoundHint adds the way out to a ledger the source no longer has.
func notFoundHint(err error, cfg *config) error {
	if errors.Is(err, capture.ErrNotFound) && cfg.archiveURL() == "" && cfg.source() != sourceFile {
		return failureErrorf("%v\n(RPC keeps only recent ledgers; read older ones from a history archive with --archive-url)", err)
	}
	return err
}

func newCaptureLedgerHeaderCmd(cfg *config, stdout io.Writer) *cobra.Command {
	return &cobra.Command{
		Use:   "ledger-header [<seq>|latest]",
		Short: "Record one ledger header (LedgerHeaderHistoryEntry)",
		Long: `Fetch the header of one ledger — the latest when no sequence is given — and
write it as a LedgerHeaderHistoryEntry fixture named ledger_<seq>_header,
stamped with the network and ledger so focus verify can re-check it.

The fixture is what the ledger assertions read: AssertLedgerHeader,
AssertFeePool, AssertFeePoolChanged and the inflation helpers.

RPC keeps only recent ledgers (about the last 7 days on the public
endpoints). A ledger older than that is read from a history archive with
--archive-url. With --file-source the header is read from
ledger-<seq>.header.xdr in that directory instead of the network, and
"latest" is the highest-numbered one there.`,
		Example: `  focus capture ledger-header --out testdata/
  focus capture ledger-header 1234567 --out testdata/
  focus capture ledger-header 1234567 --file-source testdata/dumps/ --out testdata/
  focus capture ledger-header 3966820 --network mainnet \
    --archive-url https://history.stellar.org/prd/core-live/core_live_001`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			src, primary, err := openLedgerSource(cfg)
			if err != nil {
				return err
			}
			ctx := cmd.Context()

			var record capture.Record
			if len(args) == 0 || strings.EqualFold(args[0], "latest") {
				headers, ok := primary.(capture.HeaderSource)
				if !ok {
					return usageErrorf("source %q cannot report the latest ledger; name the ledger sequence", primary.Name())
				}
				record, err = capture.FetchLedgerHeader(ctx, headers)
				if err != nil {
					return err
				}
				record.Name = capture.LedgerHeaderRecordName(record.Ledger)
			} else {
				sequence, err := parseLedgerSequence(args[0])
				if err != nil {
					return err
				}
				if err := checkRetention(ctx, cfg, primary, sequence, sequence); err != nil {
					return err
				}
				headers, ok := src.(capture.LedgerHeaderSource)
				if !ok {
					return usageErrorf("source %q does not serve ledger headers", src.Name())
				}
				record, err = headers.LedgerHeaderAt(ctx, sequence)
				if err != nil {
					return notFoundHint(err, cfg)
				}
				record.Name = capture.LedgerHeaderRecordName(sequence)
			}

			return writeFixtures(ctx, src, []capture.Record{record},
				cfg.outDir(), cfg.prefix(), cfg.force(), false, capture.Sanitizer{}, cfg.keepEndpoint(), stdout)
		},
	}
}

func newCaptureLedgersCmd(cfg *config, stdout io.Writer) *cobra.Command {
	var (
		from, to uint32
		withMeta bool
	)

	cmd := &cobra.Command{
		Use:   "ledgers --from N --to M",
		Short: "Record a consecutive range of ledger headers",
		Long: `Capture ledgers --from through --to, inclusive, and write:

  - one LedgerHeaderHistoryEntry fixture per ledger, ledger_<seq>_header,
    each re-checkable by focus verify;
  - with --with-meta, one LedgerCloseMeta fixture per ledger, ledger_<seq>_meta;
  - a manifest, ledgers_<from>-<to>.ledgers.json, holding the whole run in
    order, which capture.VerifyLedgerBatch re-checks as one unit.

Requests are spaced by --rate (100ms when not given) and a failed ledger is
retried with exponential backoff (--max-retries, --retry-delay), so a long
range does not trip a public endpoint's rate limit.

RPC keeps only recent ledgers (about the last 7 days on the public
endpoints). A range that starts before the oldest ledger the endpoint serves
is refused before anything is fetched; read it from a history archive with
--archive-url instead. With --file-source the ledgers are read from
ledger-<seq>.header.xdr (and ledger-<seq>.meta.xdr) in that directory, so CI
can re-check large fixtures against local dumps instead of a public RPC.`,
		Example: `  focus capture ledgers --from 1234560 --to 1234569 --out testdata/ledgers/
  focus capture ledgers --from 1234560 --to 1234569 --with-meta --rate 250ms --out testdata/ledgers/
  focus capture ledgers --from 1234560 --to 1234569 --file-source testdata/dumps/ --out testdata/ledgers/`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if from == 0 || to == 0 {
				return usageErrorf("give the range with --from and --to (ledger sequences of at least 1)")
			}
			if to < from {
				return usageErrorf("--to %d is before --from %d", to, from)
			}
			rate := cfg.v.GetDuration(keyLedgerRate)
			if rate < 0 {
				return usageErrorf("rate must not be negative, got %s", rate)
			}

			src, primary, err := openLedgerSource(cfg)
			if err != nil {
				return err
			}
			ctx := cmd.Context()
			if err := checkRetention(ctx, cfg, primary, from, to); err != nil {
				return err
			}

			manifestPath := filepath.Join(cfg.outDir(),
				fmt.Sprintf("%sledgers_%d-%d.ledgers.json", prefixWithSeparator(cfg.prefix()), from, to))
			if !cfg.force() {
				if _, err := os.Stat(manifestPath); err == nil {
					return usageErrorf("%s already exists; pass --force to overwrite it", manifestPath)
				}
			}

			bundle, err := capture.CaptureLedgerRangeWithOptions(ctx, src, from, to, capture.LedgerRangeOptions{
				Interval:     rate,
				Retries:      cfg.maxRetries(),
				Backoff:      cfg.retryDelay(),
				WithMeta:     withMeta,
				KeepEndpoint: cfg.keepEndpoint(),
			})
			if err != nil {
				return notFoundHint(err, cfg)
			}

			records := make([]capture.Record, 0, len(bundle.Ledgers)*2)
			for _, entry := range bundle.Ledgers {
				records = append(records, capture.Record{
					Name:   capture.LedgerHeaderRecordName(entry.Sequence),
					Type:   entry.Type,
					XDR:    entry.XDR,
					Ledger: entry.Sequence,
					Description: fmt.Sprintf("header of ledger %d (%s, protocol %d, close time %d)",
						entry.Sequence, entry.Hash, entry.ProtocolVersion, entry.CloseTime),
				})
				if entry.MetaXDR != "" {
					records = append(records, capture.Record{
						Name:        capture.LedgerMetaRecordName(entry.Sequence),
						Type:        capture.LedgerCloseMetaType,
						XDR:         entry.MetaXDR,
						Ledger:      entry.Sequence,
						Description: fmt.Sprintf("close metadata of ledger %d (%s)", entry.Sequence, entry.Hash),
					})
				}
			}
			if err := writeFixtures(ctx, src, records,
				cfg.outDir(), cfg.prefix(), cfg.force(), false, capture.Sanitizer{}, cfg.keepEndpoint(), stdout); err != nil {
				return err
			}

			if err := os.MkdirAll(cfg.outDir(), 0o755); err != nil {
				return failureErrorf("creating %s: %v", cfg.outDir(), err)
			}
			if err := bundle.Save(manifestPath); err != nil {
				return failureErrorf("%v", err)
			}
			_, err = fmt.Fprintf(stdout, "wrote %s  (%d ledgers, %d-%d)\n", manifestPath, len(bundle.Ledgers), from, to)
			return err
		},
	}

	flags := cmd.Flags()
	flags.Uint32Var(&from, "from", 0, "first ledger of the range (required)")
	flags.Uint32Var(&to, "to", 0, "last ledger of the range, inclusive (required)")
	flags.BoolVar(&withMeta, "with-meta", false, "also record each ledger's LedgerCloseMeta")
	flags.Duration("rate", 0, "minimum time between two requests (default 100ms)")
	cfg.bindAs(flags, keyLedgerRate, "rate")
	return cmd
}

// parseLedgerSequence reads a ledger sequence argument.
func parseLedgerSequence(arg string) (uint32, error) {
	n, err := strconv.ParseUint(arg, 10, 32)
	if err != nil || n == 0 {
		return 0, usageErrorf("ledger %q is not a ledger sequence (a whole number of at least 1) or \"latest\"", arg)
	}
	return uint32(n), nil
}

// prefixWithSeparator renders --prefix the way fixture names use it.
func prefixWithSeparator(prefix string) string {
	if prefix == "" {
		return ""
	}
	return prefix + "_"
}
