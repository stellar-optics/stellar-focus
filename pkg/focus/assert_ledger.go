package focus

import (
	"time"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// Ledger close meta assertions read the protocol version and close time a
// LedgerCloseMeta fixture was captured at. Tests comparing fixtures across
// networks need to know both: a fixture that belongs to the wrong protocol,
// or whose close time falls outside the window a test believes it is
// looking at, invalidates whatever else the fixture shows.
//
// LedgerCloseMeta carries its ledger header in one of three arms — V0, V1 or
// V2 — that otherwise differ in what else they record. Both assertions read
// through xdr.LedgerCloseMeta's own ProtocolVersion and LedgerCloseTime
// accessors, which already switch on the arm, so there is nothing
// version-specific here beyond trusting the SDK to keep that switch current.

// AssertLedgerCloseMetaProtocol checks that meta belongs to protocol version
// wantProtocol.
//
// It accepts any LedgerCloseMeta — V0, V1 or V2 alike — in any Value form:
// an xdr.LedgerCloseMeta, base64 XDR, raw bytes or a decoded *lens.Value.
func AssertLedgerCloseMetaProtocol(t TB, meta Value, wantProtocol uint32, opts ...Option) bool {
	t.Helper()
	const assertion = "AssertLedgerCloseMetaProtocol"
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	lcm, ok := ledgerCloseMetaFrom(t, name, meta)
	if !ok {
		return false
	}

	var got uint32
	if !guard(t, name, func() { got = lcm.ProtocolVersion() }) {
		return false
	}
	if got == wantProtocol {
		return true
	}

	t.Errorf("%s: ledger %d closed at protocol version %d, want %d",
		name, ledgerSeqOf(lcm), got, wantProtocol)
	return false
}

// AssertLedgerCloseTime checks that meta's close time falls within
// [minUnix, maxUnix], inclusive, where both bounds are Unix seconds.
//
// It accepts any LedgerCloseMeta — V0, V1 or V2 alike — in any Value form.
func AssertLedgerCloseTime(t TB, meta Value, minUnix, maxUnix int64, opts ...Option) bool {
	t.Helper()
	const assertion = "AssertLedgerCloseTime"
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	if minUnix > maxUnix {
		t.Errorf("%s: minUnix %d is after maxUnix %d; the bounds are reversed",
			name, minUnix, maxUnix)
		return false
	}

	lcm, ok := ledgerCloseMetaFrom(t, name, meta)
	if !ok {
		return false
	}

	var got int64
	if !guard(t, name, func() { got = lcm.LedgerCloseTime() }) {
		return false
	}
	if got >= minUnix && got <= maxUnix {
		return true
	}

	t.Errorf("%s: ledger %d closed at %s (unix %d), want between %s and %s (unix %d..%d)",
		name, ledgerSeqOf(lcm),
		formatUnix(got), got,
		formatUnix(minUnix), formatUnix(maxUnix), minUnix, maxUnix)
	return false
}

// ledgerCloseMetaFrom reads a LedgerCloseMeta argument in any Value form and
// reports a test failure when it cannot.
func ledgerCloseMetaFrom(t TB, assertion string, v Value) (xdr.LedgerCloseMeta, bool) {
	t.Helper()
	lcm, err := xdrAs[xdr.LedgerCloseMeta](v, "LedgerCloseMeta")
	if err != nil {
		t.Errorf("%s: ledger close meta value could not be read: %v", assertion, err)
		return xdr.LedgerCloseMeta{}, false
	}
	return lcm, true
}

// ledgerSeqOf names the ledger a failure message is about. It calls a
// generated accessor through the same union switch ProtocolVersion and
// LedgerCloseTime use, so a malformed meta that would panic there is
// already behind this function's own guard in the caller.
func ledgerSeqOf(meta xdr.LedgerCloseMeta) uint32 {
	return meta.LedgerSequence()
}

// formatUnix renders a Unix second count as UTC RFC3339, alongside which
// every message here also prints the raw seconds.
func formatUnix(unix int64) string {
	return time.Unix(unix, 0).UTC().Format(time.RFC3339)
}
