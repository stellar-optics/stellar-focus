package capture

// Re-capturing a fixture from its provenance.
//
// A fixture records where it came from — network, passphrase, transaction,
// ledger — and how it was masked: anonymized addresses, sanitized memos and
// data. That is enough to capture it again faithfully, which is what a
// legitimately drifted fixture needs. Reconstructing the capture flags by
// hand is how a re-capture forgets --mask-addresses and leaks the addresses
// the original hid; doing it here, from the record, cannot forget.

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

// ErrNoProvenance reports a fixture that records nothing to re-fetch it
// from: one written by hand, or one with no transaction hash.
var ErrNoProvenance = errors.New("fixture has no capture provenance to re-fetch it from")

// ErrPassphraseMismatch reports a source on a different network from the
// one a fixture is bound to.
var ErrPassphraseMismatch = errors.New("network passphrase mismatch")

// checkFixturePassphrase refuses a source whose network passphrase differs
// from the one a fixture records. A fixture that records none passes.
func checkFixturePassphrase(ctx context.Context, src Source, f *golden.Fixture) error {
	if f.Captured == nil || f.Captured.NetworkPassphrase == "" {
		return nil
	}
	passphrase, err := resolvePassphrase(ctx, src)
	if err != nil {
		return err
	}
	if passphrase == "" {
		return fmt.Errorf("capture source cannot verify the fixture network passphrase " +
			"(give the passphrase explicitly with --passphrase)")
	}
	if passphrase != f.Captured.NetworkPassphrase {
		return fmt.Errorf("%w: fixture is bound to %q, source reports %q",
			ErrPassphraseMismatch, f.Captured.NetworkPassphrase, passphrase)
	}
	return nil
}

// Recapture fetches again the record a fixture was captured from, and masks
// it the way the original capture did.
//
// The transaction is re-fetched by the hash and ledger in the fixture's
// provenance, after the source's network passphrase is checked against the
// one the fixture is bound to. An anonymized fixture has its addresses
// replaced by the same deterministic mock accounts; a sanitized one is
// sanitized again, with the masks InferSanitizer reads from it. The record
// returned has the fixture's XDR type, and is marked Anonymized and
// Sanitized as the original was, ready for Capture.
//
// A fixture with no provenance is ErrNoProvenance; a source on another
// network is ErrPassphraseMismatch; a transaction the source no longer has
// wraps ErrNotFound.
func Recapture(ctx context.Context, src Source, f *golden.Fixture) (Record, error) {
	if f == nil || f.Captured == nil || f.Captured.TxHash == "" {
		return Record{}, ErrNoProvenance
	}
	if err := checkFixturePassphrase(ctx, src, f); err != nil {
		return Record{}, err
	}

	records, err := FetchTransaction(ctx, src, f.Captured.TxHash, f.Captured.Ledger)
	if err != nil {
		return Record{}, fmt.Errorf("re-fetching %s: %w", f.Captured.TxHash, err)
	}

	index := -1
	for i, r := range records {
		if r.Type == f.Type {
			index = i
			break
		}
	}
	if index < 0 {
		return Record{}, fmt.Errorf("the network no longer returns a %s for transaction %s: %w",
			f.Type, f.Captured.TxHash, ErrNotFound)
	}
	record := records[index]

	if f.Captured.Anonymized {
		masked, err := Anonymize([]Record{record})
		if err != nil {
			return Record{}, err
		}
		record = masked[0]
		record.Anonymized = true
	}
	if f.Captured.Sanitized {
		sanitized, err := InferSanitizer(f).Sanitize([]Record{record})
		if err != nil {
			return Record{}, err
		}
		record = sanitized[0]
		record.Sanitized = true
	}
	if record.Ledger == 0 {
		record.Ledger = f.Captured.Ledger
	}
	if record.TxHash == "" {
		record.TxHash = f.Captured.TxHash
	}
	return record, nil
}

// InferSanitizer reads, from the placeholders a sanitized fixture carries,
// which masks its capture applied.
//
// Provenance records that a fixture was sanitized but not how, so the
// placeholders are the evidence: a redacted memo means --mask-memo, and so
// on. When a sanitized fixture carries no placeholder at all, every mask is
// turned on, so a re-capture never reveals more than the original did. A
// fixture that was not sanitized gets a sanitizer that does nothing.
func InferSanitizer(f *golden.Fixture) Sanitizer {
	if f == nil || f.Captured == nil || !f.Captured.Sanitized {
		return Sanitizer{}
	}
	raw, err := base64.StdEncoding.DecodeString(f.XDR)
	if err != nil {
		raw = []byte(f.XDR)
	}
	soroban := hasSorobanRedaction(raw)
	s := Sanitizer{
		MaskMemo:       bytes.Contains(raw, []byte(RedactedMemo)),
		ScrubData:      bytes.Contains(raw, []byte(RedactedData)),
		ScrubKeys:      bytes.Contains(raw, []byte(RedactedSecretKey)),
		ScrubScStrings: soroban,
		ScrubScBytes:   soroban,
	}
	if !s.Enabled() {
		return Sanitizer{
			MaskMemo: true, ScrubData: true, ScrubKeys: true,
			ScrubScStrings: true, ScrubScBytes: true,
		}
	}
	return s
}

// hasSorobanRedaction reports whether raw holds a deterministic Soroban
// redaction: RedactionPrefix not opened by the "[" of a bracketed
// placeholder. A string redaction cannot be told from a bytes one, so both
// are re-applied; scrubbing more than the original did never unmasks data.
func hasSorobanRedaction(raw []byte) bool {
	prefix := []byte(RedactionPrefix)
	for i := 0; ; {
		j := bytes.Index(raw[i:], prefix)
		if j < 0 {
			return false
		}
		at := i + j
		if at == 0 || raw[at-1] != '[' {
			return true
		}
		i = at + len(prefix)
	}
}
