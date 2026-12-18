package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/fakesource"
	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// testLedgerHeader builds the header of ledger sequence, with the network
// parameters the ledger assertions read.
func testLedgerHeader(sequence uint32) xdr.LedgerHeaderHistoryEntry {
	entry := xdr.LedgerHeaderHistoryEntry{
		Header: xdr.LedgerHeader{
			LedgerVersion: 22,
			LedgerSeq:     xdr.Uint32(sequence),
			TotalCoins:    1_000_000_000_000_000,
			FeePool:       xdr.Int64(4_000 + int64(sequence)),
			BaseFee:       100,
			BaseReserve:   5_000_000,
			MaxTxSetSize:  100,
			ScpValue: xdr.StellarValue{
				CloseTime: xdr.TimePoint(1_700_000_000 + uint64(sequence)*5),
			},
		},
	}
	entry.Hash[0] = byte(sequence)
	entry.Hash[1] = byte(sequence >> 8)
	return entry
}

// writeLedgerDumps writes header (and close metadata) dumps for ledgers from
// through to into dir, as FileSource reads them.
func writeLedgerDumps(t *testing.T, dir string, from, to uint32) {
	t.Helper()
	for seq := from; seq <= to; seq++ {
		entry := testLedgerHeader(seq)
		header, err := xdr.MarshalBase64(entry)
		if err != nil {
			t.Fatalf("encoding header %d: %v", seq, err)
		}
		meta, err := xdr.MarshalBase64(xdr.LedgerCloseMeta{
			V:  0,
			V0: &xdr.LedgerCloseMetaV0{LedgerHeader: entry},
		})
		if err != nil {
			t.Fatalf("encoding meta %d: %v", seq, err)
		}
		for name, payload := range map[string]string{
			capture.LedgerHeaderFileName(seq): header,
			capture.LedgerMetaFileName(seq):   meta,
		} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte(payload), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestCaptureLedgerHeaderFromFileSource(t *testing.T) {
	t.Setenv("FOCUS_VERIFY_CACHE", filepath.Join(t.TempDir(), "verify-cache.json"))
	dumps, out := t.TempDir(), t.TempDir()
	writeLedgerDumps(t, dumps, 100, 102)

	stdout, _, err := run(t, "capture", "ledger-header", "101",
		"--file-source", dumps, "--network", "testnet", "--out", out)
	if err != nil {
		t.Fatalf("capture ledger-header: %v", err)
	}
	path := filepath.Join(out, "ledger_101_header.golden.json")
	if !strings.Contains(stdout, path) {
		t.Errorf("output does not name %s:\n%s", path, stdout)
	}

	f, err := golden.Load(path)
	if err != nil {
		t.Fatalf("golden.Load: %v", err)
	}
	if f.Type != capture.LedgerHeaderType || f.Captured == nil || f.Captured.Ledger != 101 {
		t.Fatalf("fixture is not a header of ledger 101: %+v", f)
	}
	focus.AssertLedgerHeader(t, f.XDR, 101, 100, 5_000_000)
	focus.AssertFeePool(t, f.XDR, 4_101)

	// "latest" is the highest-numbered dump.
	if _, _, err := run(t, "capture", "ledger-header", "latest",
		"--file-source", dumps, "--out", out); err != nil {
		t.Fatalf("capture ledger-header latest: %v", err)
	}
	latest, err := golden.Load(filepath.Join(out, "ledger_102_header.golden.json"))
	if err != nil {
		t.Fatalf("latest header was not written: %v", err)
	}
	focus.AssertLedgerHeader(t, latest.XDR, 102, 100, 5_000_000)

	// The header fixture is re-checkable, offline, against the same dumps.
	stdout, _, err = run(t, "verify", out, "--file-source", dumps, "--network", "testnet")
	if err != nil {
		t.Fatalf("verify: %v\n%s", err, stdout)
	}
	if !strings.Contains(stdout, "2 checked: 2 ok") {
		t.Errorf("header fixtures did not verify:\n%s", stdout)
	}

	// A dump that changed under the fixture is drift.
	changed := testLedgerHeader(101)
	changed.Header.BaseFee = 200
	payload, err := xdr.MarshalBase64(changed)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dumps, capture.LedgerHeaderFileName(101)), []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err = run(t, "verify", out, "--file-source", dumps, "--network", "testnet")
	if code, _ := ExitCode(err); code != ExitDrift {
		t.Errorf("verify of a changed header: exit %d (%v), want %d", code, err, ExitDrift)
	}
}

func TestCaptureLedgerHeaderRejectsBadSequence(t *testing.T) {
	_, _, err := run(t, "capture", "ledger-header", "nope", "--file-source", t.TempDir())
	if !IsUsage(err) {
		t.Fatalf("err = %v, want a usage error", err)
	}
}

func TestCaptureLedgersWritesFixturesAndManifest(t *testing.T) {
	dumps, out := t.TempDir(), t.TempDir()
	writeLedgerDumps(t, dumps, 200, 202)

	stdout, _, err := run(t, "capture", "ledgers", "--from", "200", "--to", "202", "--with-meta",
		"--rate", "1ms", "--file-source", dumps, "--network", "testnet", "--out", out)
	if err != nil {
		t.Fatalf("capture ledgers: %v", err)
	}

	for seq := uint32(200); seq <= 202; seq++ {
		header, err := golden.Load(filepath.Join(out, capture.LedgerHeaderRecordName(seq)+".golden.json"))
		if err != nil {
			t.Fatalf("header %d: %v", seq, err)
		}
		focus.AssertLedgerHeader(t, header.XDR, seq, 100, 5_000_000)

		meta, err := golden.Load(filepath.Join(out, capture.LedgerMetaRecordName(seq)+".golden.json"))
		if err != nil {
			t.Fatalf("meta %d: %v", seq, err)
		}
		var lcm xdr.LedgerCloseMeta
		if err := xdr.SafeUnmarshalBase64(meta.XDR, &lcm); err != nil {
			t.Fatalf("meta %d does not decode: %v", seq, err)
		}
		focus.AssertLedgerCloseMetaProtocol(t, lcm, 22)
	}

	manifest := filepath.Join(out, "ledgers_200-202.ledgers.json")
	if !strings.Contains(stdout, manifest) {
		t.Errorf("output does not name the manifest:\n%s", stdout)
	}
	batch, err := capture.LoadLedgerBatchBundle(manifest)
	if err != nil {
		t.Fatalf("LoadLedgerBatchBundle: %v", err)
	}
	if len(batch.Ledgers) != 3 || batch.Start != 200 || batch.End != 202 || batch.Ledgers[0].MetaXDR == "" {
		t.Fatalf("manifest = %+v", batch)
	}
	src := capture.NewFileSource(dumps).ForNetwork("testnet")
	for _, result := range capture.VerifyLedgerBatch(context.Background(), src, batch) {
		if !result.Match || result.Err != nil {
			t.Errorf("%s did not verify: %+v", result.Path, result)
		}
	}

	// The manifest is not clobbered without --force.
	_, _, err = run(t, "capture", "ledgers", "--from", "200", "--to", "202",
		"--file-source", dumps, "--out", out)
	if !IsUsage(err) {
		t.Errorf("re-capture without --force: err = %v, want a usage error", err)
	}
}

func TestCaptureLedgersValidatesTheRange(t *testing.T) {
	for _, args := range [][]string{
		{"--to", "5"},
		{"--from", "9", "--to", "5"},
	} {
		_, _, err := run(t, append([]string{"capture", "ledgers", "--file-source", t.TempDir()}, args...)...)
		if !IsUsage(err) {
			t.Errorf("%v: err = %v, want a usage error", args, err)
		}
	}
}

// retentionSource is a fake RPC with a retention window, whose ledgers fail
// a set number of times before they are served.
type retentionSource struct {
	*fakesource.Source
	oldest, latest uint32
	failures       int32
	calls          atomic.Int32
}

func (s *retentionSource) LedgerRetention(context.Context) (uint32, uint32, error) {
	return s.oldest, s.latest, nil
}

func (s *retentionSource) LedgerHeaderAt(_ context.Context, sequence uint32) (capture.Record, error) {
	if s.calls.Add(1) <= s.failures {
		return capture.Record{}, errors.New("429 too many requests")
	}
	payload, err := xdr.MarshalBase64(testLedgerHeader(sequence))
	if err != nil {
		return capture.Record{}, err
	}
	return capture.Record{Type: capture.LedgerHeaderType, XDR: payload, Ledger: sequence}, nil
}

func withLedgerSource(t *testing.T, src capture.Source) {
	t.Helper()
	original := newSource
	newSource = func(_, _, _ string, _ time.Duration) capture.Source { return src }
	t.Cleanup(func() { newSource = original })
}

func TestCaptureLedgersRefusesARangeOlderThanRetention(t *testing.T) {
	withLedgerSource(t, &retentionSource{
		Source: fakesource.New(capture.NetworkTestnet, "https://rpc.example"),
		oldest: 1_000, latest: 2_000,
	})

	_, _, err := run(t, "capture", "ledgers", "--from", "500", "--to", "1500", "--out", t.TempDir())
	if err == nil {
		t.Fatal("a range older than retention was captured")
	}
	for _, want := range []string{"older than the oldest ledger", "1000", "--archive-url"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}

	_, _, err = run(t, "capture", "ledger-header", "2500", "--out", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "has not closed yet") {
		t.Errorf("a future ledger: err = %v", err)
	}
}

func TestCaptureLedgersRetriesFailedRequests(t *testing.T) {
	src := &retentionSource{
		Source: fakesource.New(capture.NetworkTestnet, "https://rpc.example"),
		oldest: 1, latest: 100, failures: 2,
	}
	withLedgerSource(t, src)
	out := t.TempDir()

	if _, _, err := run(t, "capture", "ledgers", "--from", "10", "--to", "11",
		"--rate", "1ms", "--retry-delay", "1ms", "--out", out); err != nil {
		t.Fatalf("capture ledgers: %v", err)
	}
	if got := src.calls.Load(); got != 4 {
		t.Errorf("source was asked %d times, want 4 (2 failures, then 2 ledgers)", got)
	}
	if _, err := golden.Load(filepath.Join(out, "ledger_11_header.golden.json")); err != nil {
		t.Errorf("ledger 11 was not written: %v", err)
	}
}
