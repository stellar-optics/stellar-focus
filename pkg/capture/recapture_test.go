package capture_test

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestRecaptureMasksLikeTheOriginal(t *testing.T) {
	t.Parallel()
	const hash = "abc123"
	src := sourceWithTransaction(t, hash)
	records, err := src.Transaction(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}

	masked, err := capture.Anonymize(records[:1])
	if err != nil {
		t.Fatal(err)
	}
	masked[0].Anonymized = true
	fixtures, err := capture.Capture(context.Background(), src, masked, capturedAt)
	if err != nil {
		t.Fatal(err)
	}

	rec, err := capture.Recapture(context.Background(), src, fixtures[0])
	if err != nil {
		t.Fatalf("Recapture: %v", err)
	}
	if !rec.Anonymized {
		t.Error("the re-capture is not marked anonymized")
	}
	if rec.XDR != fixtures[0].XDR {
		t.Error("the re-capture of an unchanged anonymized fixture differs from it")
	}
	if rec.XDR == records[0].XDR {
		t.Error("the re-capture carries the real addresses")
	}
}

func TestRecaptureRefusals(t *testing.T) {
	t.Parallel()
	const hash = "abc123"
	src := sourceWithTransaction(t, hash)

	hand, err := golden.Build(envelopeXDR(t), "TransactionEnvelope", "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := capture.Recapture(context.Background(), src, hand); !errors.Is(err, capture.ErrNoProvenance) {
		t.Errorf("hand-written fixture: err = %v, want ErrNoProvenance", err)
	}

	records, err := src.Transaction(context.Background(), hash)
	if err != nil {
		t.Fatal(err)
	}
	fixtures, err := capture.Capture(context.Background(), src, records[:1], capturedAt)
	if err != nil {
		t.Fatal(err)
	}
	src.Passphrase = "Some Other Network ; 2026"
	if _, err := capture.Recapture(context.Background(), src, fixtures[0]); !errors.Is(err, capture.ErrPassphraseMismatch) {
		t.Errorf("other network: err = %v, want ErrPassphraseMismatch", err)
	}
}

func TestInferSanitizer(t *testing.T) {
	t.Parallel()
	if s := capture.InferSanitizer(&golden.Fixture{}); s.Enabled() {
		t.Errorf("an unsanitized fixture inferred %+v", s)
	}
	f := &golden.Fixture{XDR: envelopeXDR(t), Captured: &golden.Provenance{Sanitized: true}}
	if s := capture.InferSanitizer(f); !s.MaskMemo || !s.ScrubData || !s.ScrubKeys ||
		!s.ScrubScStrings || !s.ScrubScBytes {
		t.Errorf("a sanitized fixture with no placeholder must enable every mask, got %+v", s)
	}

	sanitized := func(payload string) *golden.Fixture {
		return &golden.Fixture{
			XDR:      base64.StdEncoding.EncodeToString([]byte(payload)),
			Captured: &golden.Provenance{Sanitized: true},
		}
	}
	got := capture.InferSanitizer(sanitized("x" + capture.RedactedMemo + "y"))
	if want := (capture.Sanitizer{MaskMemo: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("memo placeholder only: got %+v, want %+v", got, want)
	}
	got = capture.InferSanitizer(sanitized("x" + capture.RedactedData + "REDACTED_0a1b"))
	if want := (capture.Sanitizer{ScrubData: true, ScrubScStrings: true, ScrubScBytes: true}); !reflect.DeepEqual(got, want) {
		t.Errorf("data placeholder and Soroban redaction: got %+v, want %+v", got, want)
	}
}
