package cli

// focus verify --update: re-capture drifted fixtures from their provenance.
//
// A drift is sometimes the point — a ledger entry legitimately changed, or a
// fixture was captured before an RPC fix — and the remedy is to capture it
// again. Doing that by hand means reconstructing the capture's flags from
// the fixture's provenance, and forgetting one of them (--mask-addresses,
// say) leaks exactly what the original capture hid. --update reads the
// provenance instead, so the rewritten fixture keeps the original's network,
// passphrase, format, compression, description, anonymization and
// sanitization.

import (
	"context"
	"errors"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// maskedFixture reports whether a fixture's addresses or data were masked at
// capture, so it can only be compared with a re-capture masked the same way.
func maskedFixture(f *golden.Fixture) bool {
	return f.Captured != nil && f.Captured.TxHash != "" && (f.Captured.Anonymized || f.Captured.Sanitized)
}

// verifyByRecapture compares a masked fixture with a faithful re-capture of
// it, returning the re-capture when the two differ.
func verifyByRecapture(
	ctx context.Context,
	src capture.Source,
	path string,
	f *golden.Fixture,
) (capture.VerifyResult, *capture.Record) {
	result := capture.VerifyResult{Path: path}
	rec, err := capture.Recapture(ctx, src, f)
	if err != nil {
		result.Err = err
		return result, nil
	}
	if rec.XDR == f.XDR {
		result.Match = true
		return result, nil
	}
	stored, sErr := lens.DecodeAs(f.XDR, f.Type)
	fresh, fErr := lens.DecodeAs(rec.XDR, rec.Type)
	if sErr == nil && fErr == nil {
		if diff, dErr := lens.Diff(stored, fresh); dErr == nil {
			result.Diff = diff
		}
	}
	return result, &rec
}

// updateRefusal explains why --update leaves a fixture alone, or returns ""
// when nothing stands in its way.
func updateRefusal(f *golden.Fixture, err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, capture.ErrPassphraseMismatch):
		return "refused: " + err.Error()
	case errors.Is(err, capture.ErrNotFound):
		return "the transaction is gone from the source, so there is nothing to re-capture: " + err.Error()
	case f.Captured == nil || f.Captured.TxHash == "":
		return "refused: no capture provenance to re-capture it from"
	}
	return ""
}

// updateFixture rewrites a drifted fixture with its re-capture, returning
// the new fixture and the difference in its decoded section. In a dry run
// nothing is written.
//
// The path decides the format and compression, so both are kept; the
// description is carried over, and the provenance keeps the original's
// network, passphrase and masking with the time and endpoint of this
// capture.
func updateFixture(
	src capture.Source,
	path string,
	old *golden.Fixture,
	rec capture.Record,
	dryRun bool,
) (*golden.Fixture, string, error) {
	provenance := golden.NewProvenance(old.Captured.Network, src.Endpoint(), rec.Ledger, rec.TxHash, now())
	provenance.NetworkPassphrase = old.Captured.NetworkPassphrase
	provenance.Anonymized = old.Captured.Anonymized
	provenance.Sanitized = old.Captured.Sanitized

	fixture, err := golden.Build(rec.XDR, old.Type, old.Description, provenance)
	if err != nil {
		return nil, "", err
	}

	before, err := indentJSON(old.Decoded)
	if err != nil {
		return nil, "", err
	}
	after, err := indentJSON(fixture.Decoded)
	if err != nil {
		return nil, "", err
	}
	diff := ""
	if before != after {
		diff = diffLines(before, after)
	}

	if !dryRun {
		if err := golden.Save(path, fixture); err != nil {
			return nil, "", err
		}
	}
	return fixture, diff, nil
}
