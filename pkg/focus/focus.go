// Package focus provides XDR-aware assertions for Go tests.
//
// The point of this package is the failure message. Comparing two Stellar
// transactions with a general-purpose assertion library tells you that two
// base64 strings differ, which is true and useless. focus decodes both sides
// and shows you the field that changed:
//
//	~ V1.Tx.Operations[0].Body.PaymentOp.Amount
//	    - 1000000000  100.0000000 (stroops: 1000000000)
//	    + 2000000000  200.0000000 (stroops: 2000000000)
//
// Decoding and diffing are done by stellar-xdr-lens, so the diff in a test
// failure is the same one `lens diff` prints at the command line.
//
// # Dependencies
//
// This package depends only on the standard library, the Stellar Go SDK and
// stellar-xdr-lens. Test helpers get pulled into other people's projects, so
// it deliberately carries no assertion framework, no diff library, and no CLI
// framework. The focus command lives in a separate package that this one does
// not import.
//
// # Failure behaviour
//
// Assertions report through TB.Errorf and return false, so a test continues
// and can report several problems in one run. Import the require subpackage
// for the same assertions with TB.Fatalf semantics.
//
// Assertions never panic. A malformed input, a nil value or a decoder failure
// is reported as a test failure like any other, because a panic inside
// someone else's test run destroys the output of every other test in the
// package.
package focus

import (
	"encoding"
	"fmt"
	"os"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
)

// TB is the subset of testing.TB that focus uses.
//
// Taking an interface rather than *testing.T means these assertions work in
// benchmarks and fuzz targets, can be wrapped by a project's own helpers, and
// — importantly — lets focus test its own failure messages by passing a
// recording implementation.
//
// Cleanup and TempDir are part of the interface so helpers built on TB —
// fixture loaders, golden-file tables, anything that allocates scratch
// state — can register teardown and create isolated directories without
// asserting their way back to *testing.T. Every standard test handle
// (*testing.T, *testing.B and *testing.F) already provides both, so passing
// one of those needs no adapter. A hand-written TB implementation must add
// the two methods; delegating to an embedded testing.TB, or recording
// cleanups and running them when the fake test ends, are both sufficient.
type TB interface {
	Helper()
	Errorf(format string, args ...any)
	Fatalf(format string, args ...any)
	Name() string
	Cleanup(func())
	TempDir() string
}

// TestingT is an alias for TB for compatibility with standard testing interfaces.
type TestingT = TB

// tbLifecycle is the Cleanup/TempDir half of TB for this package's own
// recording implementations (the error adapter and the snapshot recorder).
//
// Neither recorder is a real test, so there is no test end for the testing
// package to run cleanups at: the code that created the recorder runs them
// when the assertion it wrapped returns. TempDir directories are removed by
// a registered cleanup, matching testing.T.
type tbLifecycle struct {
	cleanups []func()
}

// cleanup records fn for runCleanups. A nil fn is ignored rather than
// panicking later, in keeping with assertions never panicking.
func (l *tbLifecycle) cleanup(fn func()) {
	if fn != nil {
		l.cleanups = append(l.cleanups, fn)
	}
}

// tempDir creates a temporary directory and registers its removal. A
// creation failure is reported through report — the recorder's Fatalf —
// because TempDir has no error return, and an empty string is returned.
func (l *tbLifecycle) tempDir(report func(format string, args ...any)) string {
	dir, err := os.MkdirTemp("", "focus-*")
	if err != nil {
		report("focus: creating temp dir: %v", err)
		return ""
	}
	l.cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// runCleanups runs the registered cleanups last-in, first-out, as testing.T
// does, including any registered by a cleanup while it runs.
func (l *tbLifecycle) runCleanups() {
	for len(l.cleanups) > 0 {
		fn := l.cleanups[len(l.cleanups)-1]
		l.cleanups = l.cleanups[:len(l.cleanups)-1]
		fn()
	}
}

// Value is any XDR payload an assertion accepts. The permitted forms are:
//
//	string                          base64-encoded XDR
//	[]byte                          raw XDR bytes
//	encoding.BinaryMarshaler        any xdr.* type from the Stellar SDK
//	*lens.Value                     an already-decoded value
//
// Anything else is reported as a test failure naming what was accepted, so a
// mistake surfaces immediately rather than as a confusing diff.
//
// The looseness is deliberate. Test code holds XDR in whichever form the
// system under test produced, and requiring callers to convert at every call
// site is friction in exactly the common case.
//
// One assertion accepts a form that is not XDR at all: an event matcher
// takes a map of field names for its payload, which the contract's
// specification turns into a comparison by field name. See Event.
type Value = any

// coerce turns an accepted Value into a decoded lens value.
//
// typeName, when non-empty, forces the XDR type instead of detecting it.
// Forcing is preferred wherever the caller's intent is known, because
// detection is ambiguous for short payloads.
func coerce(v Value, typeName string) (*lens.Value, error) {
	switch val := v.(type) {
	case nil:
		return nil, fmt.Errorf("value is nil")

	case *lens.Value:
		if val == nil {
			return nil, fmt.Errorf("value is a nil *lens.Value")
		}
		if typeName != "" && !strings.EqualFold(val.Type, typeName) {
			return nil, fmt.Errorf("value is a %s, want a %s", val.Type, typeName)
		}
		return val, nil

	case lens.Value:
		return coerce(&val, typeName)

	case string:
		return decodeString(val, typeName)

	case []byte:
		// Raw XDR bytes rather than base64: re-encode so the same decode path
		// handles both, keeping error messages identical.
		return decodeString(base64Encode(val), typeName)

	case encoding.BinaryMarshaler:
		b, err := val.MarshalBinary()
		if err != nil {
			return nil, fmt.Errorf("marshalling %T: %w", v, err)
		}
		return decodeString(base64Encode(b), typeName)

	default:
		return nil, fmt.Errorf(
			"unsupported type %T; expected a base64 string, []byte, an xdr.* value, or a *lens.Value", v)
	}
}

// decodeString decodes base64 XDR, forcing typeName when one is given.
func decodeString(payload, typeName string) (*lens.Value, error) {
	payload = strings.TrimSpace(payload)
	if payload == "" {
		return nil, fmt.Errorf("value is an empty string")
	}

	var (
		decoded *lens.Value
		err     error
	)
	if typeName != "" {
		decoded, err = lens.DecodeAs(payload, typeName)
	} else {
		decoded, err = lens.Decode(payload)
	}
	if err != nil {
		if typeName != "" && !strings.Contains(err.Error(), "is not a valid "+typeName) {
			// Name the type the assertion wanted in focus's own words, so the
			// message does not change shape with lens's error wording.
			return nil, fmt.Errorf("value is not a valid %s: %w", typeName, err)
		}
		return nil, err
	}
	return decoded, nil
}

// resolve coerces a value and reports a test failure if it cannot.
//
// Every assertion funnels its inputs through here, so a bad input always
// produces the same shape of message naming which argument was at fault.
func resolve(t TB, assertion, label string, v Value, typeName string) (*lens.Value, bool) {
	t.Helper()
	decoded, err := coerce(v, typeName)
	if err != nil {
		t.Errorf("%s: %s value could not be read: %v", assertion, label, err)
		return nil, false
	}
	return decoded, true
}

// envelopeFrom coerces a transaction envelope and returns both the decoded
// XDR and the lens value, so an assertion that reads preconditions, memos or
// signatures works from a single decode.
//
// Assertions that only inspect the lens summary go through summarize instead;
// this is for the ones that need the generated types.
func envelopeFrom(t TB, assertion string, v Value) (*xdr.TransactionEnvelope, *lens.Value, bool) {
	t.Helper()
	decoded, ok := resolve(t, assertion, "envelope", v, "TransactionEnvelope")
	if !ok {
		return nil, nil, false
	}
	env, ok := decoded.Raw.(*xdr.TransactionEnvelope)
	if !ok {
		t.Errorf("%s: value is a %s, want a TransactionEnvelope", assertion, decoded.Type)
		return nil, nil, false
	}
	return env, decoded, true
}

// guard converts a panic into a test failure.
//
// The generated XDR accessors dereference union arms without checking the
// discriminant, so a malformed value can panic deep inside the SDK. A panic
// escaping into someone's test binary takes down every other test in the
// package, so assertions run their work behind this.
func guard(t TB, assertion string, fn func()) (ok bool) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: internal error while inspecting the value: %v\n"+
				"This is a bug in stellar-focus; please report it with the XDR that triggered it.",
				assertion, r)
			ok = false
		}
	}()
	fn()
	return true
}

// Encode resolves a value into its canonical base64 XDR form and its decoded
// form, for callers building fixtures or serialising a value.
//
// typeName may be empty to detect the type, though naming it is better
// wherever the caller knows it.
func Encode(v Value, typeName string) (string, *lens.Value, error) {
	decoded, err := coerce(v, typeName)
	if err != nil {
		return "", nil, err
	}

	m, ok := decoded.Raw.(encoding.BinaryMarshaler)
	if !ok {
		return "", nil, fmt.Errorf("a %s value cannot be re-encoded to XDR", decoded.Type)
	}
	raw, err := m.MarshalBinary()
	if err != nil {
		return "", nil, fmt.Errorf("encoding %s: %w", decoded.Type, err)
	}
	return base64Encode(raw), decoded, nil
}

// CoerceForBenchmark exposes the internal coerce function for benchmarking.
// It is not intended for production use.
func CoerceForBenchmark(v Value, typeName string) (*lens.Value, error) {
	return coerce(v, typeName)
}

// LensDecodeForBenchmark exposes lens.Decode for benchmarking.
// It is not intended for production use.
func LensDecodeForBenchmark(payload string) (*lens.Value, error) {
	return lens.Decode(payload)
}

// LensDiffForBenchmark exposes lens.Diff for benchmarking.
// It is not intended for production use.
func LensDiffForBenchmark(want, got *lens.Value) (*lens.DiffResult, error) {
	return lens.Diff(want, got)
}
