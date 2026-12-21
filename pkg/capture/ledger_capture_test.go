package capture

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// retentionRangeSource is a range source that reports a retention window and
// serves close metadata.
type retentionRangeSource struct {
	*rangeSource
	oldest, latest uint32
}

func (s *retentionRangeSource) LedgerRetention(context.Context) (uint32, uint32, error) {
	return s.oldest, s.latest, nil
}

func (s *retentionRangeSource) LedgerCloseMetaAt(_ context.Context, sequence uint32) (Record, error) {
	header, ok := s.records[sequence]
	if !ok {
		return Record{}, ErrNotFound
	}
	var entry xdr.LedgerHeaderHistoryEntry
	if err := xdr.SafeUnmarshalBase64(header.XDR, &entry); err != nil {
		return Record{}, err
	}
	meta, err := xdr.MarshalBase64(xdr.LedgerCloseMeta{V: 0, V0: &xdr.LedgerCloseMetaV0{LedgerHeader: entry}})
	if err != nil {
		return Record{}, err
	}
	return Record{Type: LedgerCloseMetaType, XDR: meta, Ledger: sequence}, nil
}

func TestCheckLedgerRetention(t *testing.T) {
	t.Parallel()
	src := &retentionRangeSource{rangeSource: newRangeSource(t), oldest: 100, latest: 200}

	if err := CheckLedgerRetention(context.Background(), src, 100, 200); err != nil {
		t.Errorf("a range inside the window: %v", err)
	}
	err := CheckLedgerRetention(context.Background(), src, 50, 150)
	if !errors.Is(err, ErrLedgerOutOfRetention) || !strings.Contains(err.Error(), "--archive-url") {
		t.Errorf("a range older than the window: %v", err)
	}
	err = CheckLedgerRetention(context.Background(), src, 150, 250)
	if !errors.Is(err, ErrLedgerOutOfRetention) || !strings.Contains(err.Error(), "not closed yet") {
		t.Errorf("a range past the latest ledger: %v", err)
	}
	if err := CheckLedgerRetention(context.Background(), newRangeSource(t), 1, 2); err != nil {
		t.Errorf("a source without a window: %v", err)
	}
}

func TestCaptureLedgerRangeWithMeta(t *testing.T) {
	t.Parallel()
	src := &retentionRangeSource{rangeSource: newRangeSource(t, 10, 11)}
	opts := fastRangeOptions()
	opts.WithMeta = true

	bundle, err := CaptureLedgerRangeWithOptions(context.Background(), src, 10, 11, opts)
	if err != nil {
		t.Fatalf("CaptureLedgerRangeWithOptions: %v", err)
	}
	for _, entry := range bundle.Ledgers {
		var meta xdr.LedgerCloseMeta
		if err := xdr.SafeUnmarshalBase64(entry.MetaXDR, &meta); err != nil {
			t.Errorf("ledger %d has no usable close metadata: %v", entry.Sequence, err)
		}
	}

	if _, err := CaptureLedgerRangeWithOptions(context.Background(), newRangeSource(t, 10), 10, 10, opts); err == nil {
		t.Error("a source without close metadata captured a range with meta")
	}
}

func TestCaptureLedgerRangeDoesNotRetryAMissingLedger(t *testing.T) {
	t.Parallel()
	src := newRangeSource(t, 10)
	_, err := CaptureLedgerRangeWithOptions(context.Background(), src, 10, 11, fastRangeOptions())
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if n := len(src.calls); n != 2 {
		t.Errorf("source was asked %d times, want 2: a missing ledger is not retried", n)
	}
}

func TestFileSourceServesLedgers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, seq := range []uint32{7, 9} {
		header := headerFixture(t, 20, 100, 5000, seq, 105000000)
		if err := os.WriteFile(filepath.Join(dir, LedgerHeaderFileName(seq)), []byte(header), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	src := NewFileSource(dir).ForNetwork(NetworkTestnet)
	ctx := context.Background()

	record, err := src.LedgerHeaderAt(ctx, 7)
	if err != nil || record.Ledger != 7 || record.Type != LedgerHeaderType {
		t.Fatalf("LedgerHeaderAt(7) = %+v, %v", record, err)
	}
	if _, err := src.LedgerHeaderAt(ctx, 8); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing dump: err = %v, want ErrNotFound", err)
	}
	if _, err := src.LedgerCloseMetaAt(ctx, 7); !errors.Is(err, ErrNotFound) {
		t.Errorf("a missing meta dump: err = %v, want ErrNotFound", err)
	}

	latest, err := src.LedgerHeader(ctx)
	if err != nil || latest.Sequence != 9 || latest.LedgerHeader == "" {
		t.Fatalf("LedgerHeader() = %+v, %v; want ledger 9", latest, err)
	}

	// A dump under the wrong name is caught rather than recorded.
	if err := os.WriteFile(filepath.Join(dir, LedgerHeaderFileName(5)),
		[]byte(headerFixture(t, 21, 100, 6000, 6, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := src.LedgerHeaderAt(ctx, 5); err == nil || !strings.Contains(err.Error(), "ledger 6") {
		t.Errorf("a mislabelled dump: err = %v", err)
	}
}

func TestFallbackSourceServesLedgersFromTheArchive(t *testing.T) {
	t.Parallel()
	primary := newRangeSource(t, 20)
	archive := newRangeSource(t, 10)
	src := NewFallbackSource(primary, archive)

	if record, err := src.LedgerHeaderAt(context.Background(), 20); err != nil || record.Ledger != 20 {
		t.Errorf("a recent ledger: %+v, %v", record, err)
	}
	if record, err := src.LedgerHeaderAt(context.Background(), 10); err != nil || record.Ledger != 10 {
		t.Errorf("an archived ledger: %+v, %v", record, err)
	}
	if _, err := src.LedgerHeaderAt(context.Background(), 30); !errors.Is(err, ErrNotFound) {
		t.Errorf("a ledger neither has: err = %v", err)
	}
}

func TestVerifyLedgerHeaderAndMutatedFixtures(t *testing.T) {
	t.Parallel()
	src := newRangeSource(t, 42)
	header := src.records[42]

	fixture := &golden.Fixture{
		Format:   golden.FormatVersion,
		Type:     LedgerHeaderType,
		XDR:      header.XDR,
		Captured: &golden.Provenance{Network: NetworkTestnet, Ledger: 42},
	}
	if result := Verify(context.Background(), src, "h.golden.json", fixture); !result.Match || result.Err != nil {
		t.Errorf("an unchanged header: %+v", result)
	}

	changed := *fixture
	changed.XDR = headerFixture(t, 20, 200, 5000, 42, 105000000)
	if result := Verify(context.Background(), src, "h.golden.json", &changed); result.Match || result.Err != nil {
		t.Errorf("a changed header: %+v, want a mismatch", result)
	}

	mutated := *fixture
	mutated.Captured = &golden.Provenance{Network: NetworkTestnet, Ledger: 42, Mutated: true}
	result := Verify(context.Background(), src, "m.golden.json", &mutated)
	if result.Err == nil || !strings.Contains(result.Err.Error(), "focus mutate") {
		t.Errorf("a mutated fixture: %+v", result)
	}
}
