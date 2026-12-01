package golden_test

import (
	"testing"

	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestValidateFixtureSchemaStrict(t *testing.T) {
	t.Parallel()

	validJSON := []byte(`{
		"format": "1.0",
		"type": "TransactionEnvelope",
		"xdr": "AAAA"
	}`)
	if err := golden.ValidateFixtureSchema(validJSON, true); err != nil {
		t.Errorf("expected valid fixture to pass strict schema validation, got: %v", err)
	}

	invalidJSON := []byte(`{
		"format": "1.0",
		"type": "TransactionEnvelope",
		"xdr": "AAAA",
		"unknown_field": true
	}`)
	if err := golden.ValidateFixtureSchema(invalidJSON, true); err == nil {
		t.Error("expected strict schema validation to fail on unknown field, got nil")
	}

	missingRequired := []byte(`{
		"format": "1.0",
		"type": "TransactionEnvelope"
	}`)
	if err := golden.ValidateFixtureSchema(missingRequired, true); err == nil {
		t.Error("expected strict schema validation to fail when xdr is missing, got nil")
	}
}
