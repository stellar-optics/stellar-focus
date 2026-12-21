package focus

import (
	"fmt"
	"sort"
	"strings"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// SetOptionsWant names the SetOptions fields a test cares about. Every field
// is a pointer: a nil field is not checked, so a test that only cares about
// the home domain can leave the thresholds and signers out entirely rather
// than having to restate the values it does not care about.
//
// Signers is the exception — it is a map rather than a single pointer,
// because a SetOptions operation can touch at most one signer but an account
// entry carries many. A signer named in the map is checked for exactly that
// weight; a weight of 0 asserts the signer is absent, the protocol's own
// convention for removal. A signer the test does not name is not checked at
// all: AssertSetOptions is not a set-equality check, so a test asserting the
// home domain does not also have to restate every signer on the account.
type SetOptionsWant struct {
	// HomeDomain, when set, is the wanted home domain.
	HomeDomain *string
	// MasterWeight, when set, is the wanted weight of the account's master key.
	MasterWeight *uint32
	// LowThreshold, when set, is the wanted low-security threshold.
	LowThreshold *uint32
	// MedThreshold, when set, is the wanted medium-security threshold.
	MedThreshold *uint32
	// HighThreshold, when set, is the wanted high-security threshold.
	HighThreshold *uint32
	// Signers maps a signer's strkey address to its wanted weight. A weight of
	// 0 asserts the signer was removed or never present.
	Signers map[string]uint32
}

// AssertSetOptions checks the fields want names against opOrEntry, which
// accepts the forms a test holds a SetOptions change in:
//
//   - an xdr.SetOptionsOp or *xdr.SetOptionsOp
//   - an xdr.Operation or *xdr.Operation holding a SetOptions operation
//   - an xdr.TransactionEnvelope or *xdr.TransactionEnvelope, whose
//     SetOptions operation is read (including the inner transaction of a
//     fee bump)
//   - an xdr.AccountEntry or *xdr.AccountEntry
//   - an xdr.LedgerEntry or *xdr.LedgerEntry holding an account
//   - an xdr.TransactionMeta or *xdr.TransactionMeta, whose account entry
//     changes are searched
//
// Every field of want is a pointer (or, for Signers, a map) so that a field
// left nil is not checked at all — "unset means don't care." A field that is
// set but was never set to that value in the operation, or is absent from the
// account entry, is reported as that field's value being unset, distinct from
// it being set to a different value.
//
// The failure message lists every field that differs, not only the first one,
// so a test correcting several fields at once does not have to re-run the
// assertion field by field.
func AssertSetOptions(t TestingT, opOrEntry any, want SetOptionsWant, opts ...Option) bool {
	t.Helper()
	cfg := newConfig(opts...)
	assertion := cfg.assertionName("AssertSetOptions")

	return SafeExec(t, assertion, func() bool {
		return checkSetOptions(t, assertion, opOrEntry, want)
	})
}

// setOptionsSnapshot is opOrEntry reduced to the fields AssertSetOptions
// knows how to check, each carrying whether the source actually had a value
// for it.
type setOptionsSnapshot struct {
	hasHomeDomain bool
	homeDomain    string
	hasMaster     bool
	master        uint32
	hasLow        bool
	low           uint32
	hasMed        bool
	med           uint32
	hasHigh       bool
	high          uint32
	signers       []accountSigner
}

func checkSetOptions(t TB, assertion string, opOrEntry any, want SetOptionsWant) bool {
	t.Helper()
	if opOrEntry == nil {
		t.Errorf("%s: opOrEntry is nil", assertion)
		return false
	}

	snap, ok := setOptionsSnapshotOf(t, assertion, opOrEntry)
	if !ok {
		return false
	}

	diffs := setOptionsDiff(snap, want)
	if len(diffs) == 0 {
		return true
	}

	t.Errorf("%s: %s\n\n  %s", assertion, pluralChanges(len(diffs)), strings.Join(diffs, "\n  "))
	return false
}

// setOptionsDiff names every field of want that does not match snap.
func setOptionsDiff(snap setOptionsSnapshot, want SetOptionsWant) []string {
	var diffs []string

	if want.HomeDomain != nil {
		switch {
		case !snap.hasHomeDomain:
			diffs = append(diffs, fmt.Sprintf("home domain is unset, want %q", *want.HomeDomain))
		case snap.homeDomain != *want.HomeDomain:
			diffs = append(diffs, fmt.Sprintf("home domain is %q, want %q", snap.homeDomain, *want.HomeDomain))
		}
	}
	if want.MasterWeight != nil {
		diffs = append(diffs, diffUint32Field("master weight", snap.hasMaster, snap.master, *want.MasterWeight)...)
	}
	if want.LowThreshold != nil {
		diffs = append(diffs, diffUint32Field("low threshold", snap.hasLow, snap.low, *want.LowThreshold)...)
	}
	if want.MedThreshold != nil {
		diffs = append(diffs, diffUint32Field("medium threshold", snap.hasMed, snap.med, *want.MedThreshold)...)
	}
	if want.HighThreshold != nil {
		diffs = append(diffs, diffUint32Field("high threshold", snap.hasHigh, snap.high, *want.HighThreshold)...)
	}

	if len(want.Signers) > 0 {
		gotWeights := make(map[string]uint32, len(snap.signers))
		for _, s := range snap.signers {
			gotWeights[s.key] = s.weight
		}

		keys := make([]string, 0, len(want.Signers))
		for k := range want.Signers {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		for _, key := range keys {
			wantWeight := want.Signers[key]
			gotWeight, present := gotWeights[key]
			switch {
			case !present && wantWeight != 0:
				diffs = append(diffs, fmt.Sprintf("signer %s is absent, want weight %d", shorten(key), wantWeight))
			case present && gotWeight != wantWeight:
				diffs = append(diffs, fmt.Sprintf("signer %s weight is %d, want %d", shorten(key), gotWeight, wantWeight))
			}
		}
	}

	return diffs
}

// diffUint32Field compares one optional uint32 field, naming it in the
// message so callers of setOptionsDiff do not repeat the unset/mismatch
// formatting for every field.
func diffUint32Field(name string, has bool, got, want uint32) []string {
	if !has {
		return []string{fmt.Sprintf("%s is unset, want %d", name, want)}
	}
	if got != want {
		return []string{fmt.Sprintf("%s is %d, want %d", name, got, want)}
	}
	return nil
}

// setOptionsSnapshotOf reduces opOrEntry to the fields AssertSetOptions
// knows how to check.
func setOptionsSnapshotOf(t TB, assertion string, opOrEntry any) (setOptionsSnapshot, bool) {
	t.Helper()

	switch v := opOrEntry.(type) {
	case xdr.SetOptionsOp:
		return setOptionsSnapshotFromOp(&v), true
	case *xdr.SetOptionsOp:
		if v == nil {
			t.Errorf("%s: opOrEntry is a nil *xdr.SetOptionsOp", assertion)
			return setOptionsSnapshot{}, false
		}
		return setOptionsSnapshotFromOp(v), true
	case xdr.Operation:
		return setOptionsSnapshotFromOperation(t, assertion, v)
	case *xdr.Operation:
		if v == nil {
			t.Errorf("%s: opOrEntry is a nil *xdr.Operation", assertion)
			return setOptionsSnapshot{}, false
		}
		return setOptionsSnapshotFromOperation(t, assertion, *v)
	case xdr.AccountEntry:
		return setOptionsSnapshotFromEntry(&v), true
	case *xdr.AccountEntry:
		if v == nil {
			t.Errorf("%s: opOrEntry is a nil *xdr.AccountEntry", assertion)
			return setOptionsSnapshot{}, false
		}
		return setOptionsSnapshotFromEntry(v), true
	case xdr.LedgerEntry:
		return setOptionsSnapshotFromLedgerEntry(t, assertion, v)
	case *xdr.LedgerEntry:
		if v == nil {
			t.Errorf("%s: opOrEntry is a nil *xdr.LedgerEntry", assertion)
			return setOptionsSnapshot{}, false
		}
		return setOptionsSnapshotFromLedgerEntry(t, assertion, *v)
	case xdr.TransactionEnvelope:
		return setOptionsSnapshotFromEnvelope(t, assertion, &v)
	case *xdr.TransactionEnvelope:
		if v == nil {
			t.Errorf("%s: opOrEntry is a nil *xdr.TransactionEnvelope", assertion)
			return setOptionsSnapshot{}, false
		}
		return setOptionsSnapshotFromEnvelope(t, assertion, v)
	case xdr.TransactionMeta:
		return setOptionsSnapshotFromMeta(t, assertion, v)
	case *xdr.TransactionMeta:
		if v == nil {
			t.Errorf("%s: opOrEntry is a nil *xdr.TransactionMeta", assertion)
			return setOptionsSnapshot{}, false
		}
		return setOptionsSnapshotFromMeta(t, assertion, *v)
	case *lens.Value:
		if v == nil {
			t.Errorf("%s: opOrEntry is a nil *lens.Value", assertion)
			return setOptionsSnapshot{}, false
		}
		return setOptionsSnapshotOf(t, assertion, v.Raw)
	default:
		decoded, err := coerce(opOrEntry, "")
		if err != nil {
			t.Errorf("%s: opOrEntry could not be read: %v", assertion, err)
			return setOptionsSnapshot{}, false
		}
		return setOptionsSnapshotOf(t, assertion, decoded.Raw)
	}
}

func setOptionsSnapshotFromOp(op *xdr.SetOptionsOp) setOptionsSnapshot {
	var snap setOptionsSnapshot
	if op.HomeDomain != nil {
		snap.hasHomeDomain = true
		snap.homeDomain = string(*op.HomeDomain)
	}
	if op.MasterWeight != nil {
		snap.hasMaster = true
		snap.master = uint32(*op.MasterWeight)
	}
	if op.LowThreshold != nil {
		snap.hasLow = true
		snap.low = uint32(*op.LowThreshold)
	}
	if op.MedThreshold != nil {
		snap.hasMed = true
		snap.med = uint32(*op.MedThreshold)
	}
	if op.HighThreshold != nil {
		snap.hasHigh = true
		snap.high = uint32(*op.HighThreshold)
	}
	if op.Signer != nil {
		if addr, err := op.Signer.Key.GetAddress(); err == nil {
			snap.signers = []accountSigner{{key: addr, weight: uint32(op.Signer.Weight)}}
		}
	}
	return snap
}

func setOptionsSnapshotFromEntry(entry *xdr.AccountEntry) setOptionsSnapshot {
	snap := setOptionsSnapshot{
		hasHomeDomain: true,
		homeDomain:    string(entry.HomeDomain),
		hasMaster:     true,
		master:        uint32(entry.Thresholds[0]),
		hasLow:        true,
		low:           uint32(entry.Thresholds[1]),
		hasMed:        true,
		med:           uint32(entry.Thresholds[2]),
		hasHigh:       true,
		high:          uint32(entry.Thresholds[3]),
	}
	signers, err := signersFrom(&xdr.LedgerEntry{
		Data: xdr.LedgerEntryData{Type: xdr.LedgerEntryTypeAccount, Account: entry},
	})
	if err == nil {
		snap.signers = signers
	}
	return snap
}

func setOptionsSnapshotFromOperation(t TB, assertion string, op xdr.Operation) (setOptionsSnapshot, bool) {
	t.Helper()
	if op.Body.Type != xdr.OperationTypeSetOptions || op.Body.SetOptionsOp == nil {
		t.Errorf("%s: operation is %s, want SetOptions", assertion, operationTypeName(op.Body.Type))
		return setOptionsSnapshot{}, false
	}
	return setOptionsSnapshotFromOp(op.Body.SetOptionsOp), true
}

func setOptionsSnapshotFromLedgerEntry(t TB, assertion string, entry xdr.LedgerEntry) (setOptionsSnapshot, bool) {
	t.Helper()
	if entry.Data.Type != xdr.LedgerEntryTypeAccount || entry.Data.Account == nil {
		t.Errorf("%s: ledger entry is type %s, want Account", assertion, entry.Data.Type.String())
		return setOptionsSnapshot{}, false
	}
	return setOptionsSnapshotFromEntry(entry.Data.Account), true
}

func setOptionsSnapshotFromEnvelope(t TB, assertion string, env *xdr.TransactionEnvelope) (setOptionsSnapshot, bool) {
	t.Helper()
	ops, err := transactionOperations(env)
	if err != nil {
		t.Errorf("%s: could not read operations from envelope: %v", assertion, err)
		return setOptionsSnapshot{}, false
	}
	for i := range ops {
		if ops[i].Body.Type == xdr.OperationTypeSetOptions && ops[i].Body.SetOptionsOp != nil {
			return setOptionsSnapshotFromOp(ops[i].Body.SetOptionsOp), true
		}
	}
	t.Errorf("%s: transaction envelope carries no SetOptions operation", assertion)
	return setOptionsSnapshot{}, false
}

func setOptionsSnapshotFromMeta(t TB, assertion string, meta xdr.TransactionMeta) (setOptionsSnapshot, bool) {
	t.Helper()
	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return setOptionsSnapshot{}, false
	}
	for _, c := range changes {
		if c.entryType == xdr.LedgerEntryTypeAccount && c.entry != nil && c.entry.Data.Account != nil {
			switch c.kind {
			case xdr.LedgerEntryChangeTypeLedgerEntryCreated,
				xdr.LedgerEntryChangeTypeLedgerEntryUpdated,
				xdr.LedgerEntryChangeTypeLedgerEntryRestored:
				return setOptionsSnapshotFromEntry(c.entry.Data.Account), true
			}
		}
	}
	t.Errorf("%s: meta carries no account entry changes", assertion)
	return setOptionsSnapshot{}, false
}
