package capture

// Ledger capture beyond a single header: close metadata, retention checks,
// offline dumps and the verification of a captured header fixture.
//
// A ledger range is the one capture that is easy to ask for and impossible
// to serve: public RPC keeps only about a week of ledgers, so a range from
// last month fails a few hundred requests in. The retention check here lets
// a caller say so before the first request, and name the fix — a history
// archive — instead of a wall of "not found" errors.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/stellar/go-stellar-sdk/clients/rpcclient"
	protocol "github.com/stellar/go-stellar-sdk/protocols/rpc"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// The XDR types a ledger capture records.
const (
	// LedgerHeaderType is the XDR type of a captured ledger header.
	LedgerHeaderType = "LedgerHeaderHistoryEntry"
	// LedgerCloseMetaType is the XDR type of a captured ledger's close
	// metadata.
	LedgerCloseMetaType = "LedgerCloseMeta"
)

// ErrLedgerOutOfRetention reports a ledger the source does not serve: older
// than the oldest ledger it keeps, or newer than the latest that has closed.
var ErrLedgerOutOfRetention = errors.New("ledger is outside the range the source serves")

// LedgerMetaSource serves the close metadata of one ledger by sequence.
type LedgerMetaSource interface {
	// LedgerCloseMetaAt fetches the LedgerCloseMeta of one ledger.
	LedgerCloseMetaAt(ctx context.Context, sequence uint32) (Record, error)
}

// LedgerRetentionSource reports the range of ledgers a source serves.
//
// RPC keeps a rolling window — roughly the last seven days on the public
// testnet and mainnet endpoints — and asking for anything older fails ledger
// by ledger. A source that knows its window lets a range capture fail once,
// up front, with a message that says what to do instead.
type LedgerRetentionSource interface {
	// LedgerRetention returns the oldest and latest ledger the source serves.
	LedgerRetention(ctx context.Context) (oldest, latest uint32, err error)
}

// LedgerHeaderRecordName is the record name, and so the fixture name, a
// captured header of ledger sequence is written under.
func LedgerHeaderRecordName(sequence uint32) string {
	return fmt.Sprintf("ledger_%d_header", sequence)
}

// LedgerMetaRecordName is the record name a captured LedgerCloseMeta of
// ledger sequence is written under.
func LedgerMetaRecordName(sequence uint32) string {
	return fmt.Sprintf("ledger_%d_meta", sequence)
}

// CheckLedgerRetention reports, before any ledger is fetched, a range the
// source cannot serve.
//
// A source that cannot report its retention window passes: the range is
// tried and each ledger's own error stands. The error wraps
// ErrLedgerOutOfRetention, and for a range older than the window names
// --archive-url as the way to read it.
func CheckLedgerRetention(ctx context.Context, src Source, start, end uint32) error {
	retention, ok := src.(LedgerRetentionSource)
	if !ok {
		return nil
	}
	// The window is advisory: a source that cannot report it may still
	// serve the range, so on an error the capture goes ahead.
	oldest, latest, windowErr := retention.LedgerRetention(ctx)
	if windowErr == nil && oldest != 0 && start < oldest {
		return fmt.Errorf("%w: ledger %d is older than the oldest ledger %s serves (%d); "+
			"RPC keeps only recent history (about the last 7 days on public endpoints), "+
			"so read older ledgers from a history archive with --archive-url "+
			"(for example https://history.stellar.org/prd/core-testnet/core_testnet_001 on testnet)",
			ErrLedgerOutOfRetention, start, src.Endpoint(), oldest)
	}
	if windowErr == nil && latest != 0 && end > latest {
		return fmt.Errorf("%w: ledger %d has not closed yet; the latest ledger %s serves is %d",
			ErrLedgerOutOfRetention, end, src.Endpoint(), latest)
	}
	return nil
}

// IsLedgerHeaderFixture reports whether a fixture is a captured ledger
// header that verify can re-fetch by its ledger sequence.
func IsLedgerHeaderFixture(f *golden.Fixture) bool {
	return f != nil && f.Type == LedgerHeaderType && f.Captured != nil && f.Captured.Ledger != 0
}

// verifyLedgerHeader re-fetches the header of the ledger a fixture was
// captured from and compares it with what is stored.
func verifyLedgerHeader(ctx context.Context, src Source, result VerifyResult, f *golden.Fixture) VerifyResult {
	headers, ok := src.(LedgerHeaderSource)
	if !ok {
		result.Err = fmt.Errorf("%s cannot re-fetch ledger %d: it does not serve ledger headers",
			src.Name(), f.Captured.Ledger)
		return result
	}
	record, err := headers.LedgerHeaderAt(ctx, f.Captured.Ledger)
	if err != nil {
		result.Err = fmt.Errorf("re-fetching ledger %d: %w", f.Captured.Ledger, err)
		return result
	}
	if record.XDR == f.XDR {
		result.Match = true
		return result
	}
	stored, sErr := lens.DecodeAs(f.XDR, f.Type)
	fresh, fErr := lens.DecodeAs(record.XDR, LedgerHeaderType)
	if sErr == nil && fErr == nil {
		if diff, dErr := lens.Diff(stored, fresh); dErr == nil {
			result.Diff = diff
		}
	}
	return result
}

// LedgerCloseMetaAt implements LedgerMetaSource, asking RPC for the ledger at
// sequence and keeping its close metadata.
func (s *RPCSource) LedgerCloseMetaAt(ctx context.Context, sequence uint32) (Record, error) {
	resp, err := rpcDo(ctx, s, func(c *rpcclient.Client, ctx context.Context) (protocol.GetLedgersResponse, error) {
		return c.GetLedgers(ctx, protocol.GetLedgersRequest{
			StartLedger: sequence,
			Pagination:  &protocol.LedgerPaginationOptions{Limit: 1},
		})
	})
	if err != nil {
		return Record{}, fmt.Errorf("rpc getLedgers(%d): %w", sequence, err)
	}
	for _, ledger := range resp.Ledgers {
		if ledger.Sequence != sequence {
			continue
		}
		if ledger.LedgerMetadata == "" {
			return Record{}, fmt.Errorf("rpc getLedgers(%d): response carried no metadata XDR", sequence)
		}
		return Record{
			Name:        LedgerMetaRecordName(sequence),
			Type:        LedgerCloseMetaType,
			XDR:         ledger.LedgerMetadata,
			Ledger:      sequence,
			Description: fmt.Sprintf("close metadata of ledger %d (%s)", sequence, ledger.Hash),
		}, nil
	}
	return Record{}, fmt.Errorf("ledger %d: %w", sequence, ErrNotFound)
}

// LedgerRetention implements LedgerRetentionSource from RPC's getHealth.
func (s *RPCSource) LedgerRetention(ctx context.Context) (oldest, latest uint32, err error) {
	health, err := rpcDo(ctx, s, func(c *rpcclient.Client, ctx context.Context) (protocol.GetHealthResponse, error) {
		return c.GetHealth(ctx)
	})
	if err != nil {
		return 0, 0, fmt.Errorf("rpc getHealth: %w", err)
	}
	return health.OldestLedger, health.LatestLedger, nil
}

// LedgerHeaderFileName is the file FileSource reads the header of ledger
// sequence from.
func LedgerHeaderFileName(sequence uint32) string {
	return fmt.Sprintf("ledger-%d.header.xdr", sequence)
}

// LedgerMetaFileName is the file FileSource reads the LedgerCloseMeta of
// ledger sequence from.
func LedgerMetaFileName(sequence uint32) string {
	return fmt.Sprintf("ledger-%d.meta.xdr", sequence)
}

// readDump reads one dump file by name, from the directory or the bucket.
func (s *FileSource) readDump(ctx context.Context, name string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if s.isRemote {
		return s.readRemoteXDR(ctx, s.dir+"/"+name)
	}
	return readXDRFile(filepath.Join(s.dir, name))
}

// LedgerHeaderAt implements LedgerHeaderSource, reading
// ledger-{sequence}.header.xdr: a LedgerHeaderHistoryEntry, as base64 or raw
// bytes.
func (s *FileSource) LedgerHeaderAt(ctx context.Context, sequence uint32) (Record, error) {
	name := LedgerHeaderFileName(sequence)
	payload, err := s.readDump(ctx, name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotFound) {
		return Record{}, fmt.Errorf("ledger %d: %w (no %s in %s)", sequence, ErrNotFound, name, s.dir)
	}
	if err != nil {
		return Record{}, err
	}
	fields, err := ParseLedgerHeader(payload)
	if err != nil {
		return Record{}, fmt.Errorf("%s: %w", name, err)
	}
	if fields.Sequence != sequence {
		return Record{}, fmt.Errorf("%s holds the header of ledger %d, not %d", name, fields.Sequence, sequence)
	}
	return Record{
		Name:   LedgerHeaderRecordName(sequence),
		Type:   LedgerHeaderType,
		XDR:    payload,
		Ledger: sequence,
		Description: fmt.Sprintf("header of ledger %d (protocol %d, base fee %d)",
			sequence, fields.Version, fields.BaseFee),
	}, nil
}

// LedgerCloseMetaAt implements LedgerMetaSource, reading
// ledger-{sequence}.meta.xdr.
func (s *FileSource) LedgerCloseMetaAt(ctx context.Context, sequence uint32) (Record, error) {
	name := LedgerMetaFileName(sequence)
	payload, err := s.readDump(ctx, name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotFound) {
		return Record{}, fmt.Errorf("ledger %d close metadata: %w (no %s in %s)", sequence, ErrNotFound, name, s.dir)
	}
	if err != nil {
		return Record{}, err
	}
	var meta xdr.LedgerCloseMeta
	if err := xdr.SafeUnmarshalBase64(payload, &meta); err != nil {
		return Record{}, fmt.Errorf("%s: parsing LedgerCloseMeta: %w", name, err)
	}
	return Record{
		Name:        LedgerMetaRecordName(sequence),
		Type:        LedgerCloseMetaType,
		XDR:         payload,
		Ledger:      sequence,
		Description: fmt.Sprintf("close metadata of ledger %d", sequence),
	}, nil
}

// LedgerHeader implements HeaderSource for a directory of dumps: the latest
// ledger is the highest-numbered ledger-{N}.header.xdr in it.
func (s *FileSource) LedgerHeader(ctx context.Context) (*protocol.GetLatestLedgerResponse, error) {
	if s.isRemote {
		return nil, fmt.Errorf("the latest ledger cannot be found in %s: name the ledger sequence instead", s.dir)
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.dir, err)
	}
	var sequences []uint32
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "ledger-") || !strings.HasSuffix(name, ".header.xdr") {
			continue
		}
		n, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimPrefix(name, "ledger-"), ".header.xdr"), 10, 32)
		if err != nil || n == 0 {
			continue
		}
		sequences = append(sequences, uint32(n))
	}
	if len(sequences) == 0 {
		return nil, fmt.Errorf("latest ledger: %w (no ledger-<seq>.header.xdr in %s)", ErrNotFound, s.dir)
	}
	sort.Slice(sequences, func(i, j int) bool { return sequences[i] < sequences[j] })
	latest := sequences[len(sequences)-1]

	record, err := s.LedgerHeaderAt(ctx, latest)
	if err != nil {
		return nil, err
	}
	entry, err := ledgerBatchEntry(record, latest)
	if err != nil {
		return nil, err
	}
	return &protocol.GetLatestLedgerResponse{
		Hash:            entry.Hash,
		ProtocolVersion: entry.ProtocolVersion,
		Sequence:        latest,
		LedgerCloseTime: entry.CloseTime,
		LedgerHeader:    record.XDR,
	}, nil
}

// LedgerHeaderAt implements LedgerHeaderSource, asking the primary source
// first and the fallback — typically a history archive — for a ledger the
// primary no longer keeps.
func (s *FallbackSource) LedgerHeaderAt(ctx context.Context, sequence uint32) (Record, error) {
	return fallbackLedger(s, sequence, func(src Source) (Record, bool, error) {
		headers, ok := src.(LedgerHeaderSource)
		if !ok {
			return Record{}, false, nil
		}
		record, err := headers.LedgerHeaderAt(ctx, sequence)
		return record, true, err
	})
}

// LedgerCloseMetaAt implements LedgerMetaSource with the same fallback as
// LedgerHeaderAt.
func (s *FallbackSource) LedgerCloseMetaAt(ctx context.Context, sequence uint32) (Record, error) {
	return fallbackLedger(s, sequence, func(src Source) (Record, bool, error) {
		metas, ok := src.(LedgerMetaSource)
		if !ok {
			return Record{}, false, nil
		}
		record, err := metas.LedgerCloseMetaAt(ctx, sequence)
		return record, true, err
	})
}

// fallbackLedger asks the primary and then the fallback for one ledger
// record. fetch reports false when a source cannot serve the record at all.
func fallbackLedger(s *FallbackSource, sequence uint32, fetch func(Source) (Record, bool, error)) (Record, error) {
	var primaryErr error
	if record, ok, err := fetch(s.primary); ok {
		if !errors.Is(err, ErrNotFound) {
			return record, err
		}
		primaryErr = err
	}
	record, ok, err := fetch(s.fallback)
	switch {
	case !ok && primaryErr != nil:
		return Record{}, primaryErr
	case !ok:
		return Record{}, fmt.Errorf("neither %s nor %s serves ledger %d", s.primary.Name(), s.fallback.Name(), sequence)
	case err != nil && primaryErr != nil:
		return Record{}, fmt.Errorf("%w; %s: %w", primaryErr, s.fallback.Name(), err)
	}
	return record, err
}

// LedgerHeaderAt forwards to the wrapped source, so binding a passphrase does
// not hide the ledger capture the source supports.
func (s *passphraseSource) LedgerHeaderAt(ctx context.Context, sequence uint32) (Record, error) {
	headers, ok := s.Source.(LedgerHeaderSource)
	if !ok {
		return Record{}, fmt.Errorf("%s does not serve ledger headers", s.Name())
	}
	return headers.LedgerHeaderAt(ctx, sequence)
}

// LedgerCloseMetaAt forwards to the wrapped source.
func (s *passphraseSource) LedgerCloseMetaAt(ctx context.Context, sequence uint32) (Record, error) {
	metas, ok := s.Source.(LedgerMetaSource)
	if !ok {
		return Record{}, fmt.Errorf("%s does not serve ledger close metadata", s.Name())
	}
	return metas.LedgerCloseMetaAt(ctx, sequence)
}
