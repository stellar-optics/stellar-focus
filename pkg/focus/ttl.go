package focus

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// ttlChange captures one TTL ledger entry observation derived from a
// TransactionMeta (V3 or V4).
type ttlChange struct {
	kind      xdr.LedgerEntryChangeType
	keyHash   xdr.Hash
	owner     string
	liveUntil uint32
	hasBefore bool
	before    uint32
}

// AssertTTLExtended checks that the transaction created or updated the TTL
// entry for key with LiveUntilLedgerSeq equal to wantLiveUntil.
//
// key accepts a contract data or contract code LedgerKey (from pkg/ledgerkey,
// xdr.LedgerKey, base64 XDR, raw bytes, or *lens.Value), a LedgerEntry, or an
// already-hashed TTL LedgerKey. The TTL key hash is computed internally when
// needed. Both TransactionMetaV3 and TransactionMetaV4 are supported.
func AssertTTLExtended(t TB, meta Value, key Value, wantLiveUntil uint32) bool {
	t.Helper()
	const assertion = "AssertTTLExtended"

	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return false
	}
	ttlHash, targetLabel, ok := resolveTTLKeyHash(t, assertion, key)
	if !ok {
		return false
	}

	var matched *ttlChange
	if !guard(t, assertion, func() {
		matched = findFinalTTLChange(changes, ttlHash, xdr.LedgerEntryChangeTypeLedgerEntryCreated, xdr.LedgerEntryChangeTypeLedgerEntryUpdated)
	}) {
		return false
	}

	if matched == nil {
		t.Errorf("%s: no created or updated TTL entry found for %s (%s)\n\n%s",
			assertion, targetLabel, hex.EncodeToString(ttlHash[:]),
			indent(describeTTLChanges(changes)))
		return false
	}
	if matched.liveUntil == wantLiveUntil {
		return true
	}

	t.Errorf("%s: TTL for %s (%s) is live until ledger %d, want %d\n\n%s",
		assertion, targetLabel, hex.EncodeToString(ttlHash[:]), matched.liveUntil, wantLiveUntil,
		indent(describeTTLChanges(changes)))
	return false
}

// AssertTTLAtLeast checks that the transaction created or updated the TTL
// entry for key with LiveUntilLedgerSeq greater than or equal to minLiveUntil.
//
// key accepts the same forms as AssertTTLExtended. Both TransactionMetaV3 and
// TransactionMetaV4 are supported.
func AssertTTLAtLeast(t TB, meta Value, key Value, minLiveUntil uint32) bool {
	t.Helper()
	const assertion = "AssertTTLAtLeast"

	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return false
	}
	ttlHash, targetLabel, ok := resolveTTLKeyHash(t, assertion, key)
	if !ok {
		return false
	}

	var matched *ttlChange
	if !guard(t, assertion, func() {
		matched = findFinalTTLChange(changes, ttlHash, xdr.LedgerEntryChangeTypeLedgerEntryCreated, xdr.LedgerEntryChangeTypeLedgerEntryUpdated)
	}) {
		return false
	}

	if matched == nil {
		t.Errorf("%s: no created or updated TTL entry found for %s (%s)\n\n%s",
			assertion, targetLabel, hex.EncodeToString(ttlHash[:]),
			indent(describeTTLChanges(changes)))
		return false
	}
	if matched.liveUntil >= minLiveUntil {
		return true
	}

	t.Errorf("%s: TTL for %s (%s) is live until ledger %d, want at least %d\n\n%s",
		assertion, targetLabel, hex.EncodeToString(ttlHash[:]), matched.liveUntil, minLiveUntil,
		indent(describeTTLChanges(changes)))
	return false
}

// AssertTTLExtendedBy checks that the transaction extended the TTL entry for
// key by exactly ledgers compared to its prior state in the transaction meta.
//
// Both TransactionMetaV3 and TransactionMetaV4 are supported. If the entry was
// created without a preceding state change, the assertion fails explaining
// that no prior TTL was present to compute a delta against.
func AssertTTLExtendedBy(t TB, meta Value, key Value, ledgers uint32) bool {
	t.Helper()
	const assertion = "AssertTTLExtendedBy"

	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return false
	}
	ttlHash, targetLabel, ok := resolveTTLKeyHash(t, assertion, key)
	if !ok {
		return false
	}

	var matched *ttlChange
	if !guard(t, assertion, func() {
		matched = findFinalTTLChange(changes, ttlHash, xdr.LedgerEntryChangeTypeLedgerEntryCreated, xdr.LedgerEntryChangeTypeLedgerEntryUpdated)
	}) {
		return false
	}

	if matched == nil {
		t.Errorf("%s: no created or updated TTL entry found for %s (%s)\n\n%s",
			assertion, targetLabel, hex.EncodeToString(ttlHash[:]),
			indent(describeTTLChanges(changes)))
		return false
	}
	if !matched.hasBefore {
		t.Errorf("%s: TTL for %s (%s) is live until ledger %d, but the meta has no prior TTL state to compute extension delta\n\n%s",
			assertion, targetLabel, hex.EncodeToString(ttlHash[:]), matched.liveUntil,
			indent(describeTTLChanges(changes)))
		return false
	}
	delta := int64(matched.liveUntil) - int64(matched.before)
	if delta == int64(ledgers) {
		return true
	}

	t.Errorf("%s: TTL for %s (%s) changed by %d ledger(s) (%d -> %d), want +%d\n\n%s",
		assertion, targetLabel, hex.EncodeToString(ttlHash[:]),
		delta, matched.before, matched.liveUntil, ledgers,
		indent(describeTTLChanges(changes)))
	return false
}

// resolveTTLKeyHash resolves any accepted LedgerKey/LedgerEntry into the
// SHA-256 key hash used by TTL entries, plus a human-readable label.
func resolveTTLKeyHash(t TB, assertion string, v Value) (xdr.Hash, string, bool) {
	t.Helper()

	var (
		hash  xdr.Hash
		label string
		err   error
	)
	if !guard(t, assertion, func() {
		var key xdr.LedgerKey
		key, err = coerceLedgerKey(v)
		if err != nil {
			return
		}
		if key.Type == xdr.LedgerEntryTypeTtl && key.Ttl != nil {
			hash = key.Ttl.KeyHash
			label = describeLedgerKey(key)
			return
		}
		var raw []byte
		raw, err = key.MarshalBinary()
		if err != nil {
			return
		}
		hash = xdr.Hash(sha256.Sum256(raw))
		label = describeLedgerKey(key)
	}) {
		return xdr.Hash{}, "", false
	}
	if err != nil {
		t.Errorf("%s: key could not be read: %v", assertion, err)
		return xdr.Hash{}, "", false
	}
	return hash, label, true
}

// findFinalTTLChange walks ledger changes in protocol order and returns the
// last matching TTL change of any allowed kind along with the earliest seen
// prior TTL value (from a State change or earlier update) when available.
func findFinalTTLChange(changes []ledgerChange, ttlHash xdr.Hash, allowed ...xdr.LedgerEntryChangeType) *ttlChange {
	allow := func(k xdr.LedgerEntryChangeType) bool {
		for _, a := range allowed {
			if k == a {
				return true
			}
		}
		return false
	}

	var (
		hasBefore bool
		before    uint32
		result    *ttlChange
	)
	for _, c := range changes {
		if c.entryType != xdr.LedgerEntryTypeTtl || c.entry == nil || c.entry.Data.Ttl == nil {
			continue
		}
		ttl := c.entry.Data.Ttl
		if ttl.KeyHash != ttlHash {
			continue
		}
		seq := uint32(ttl.LiveUntilLedgerSeq)
		if c.kind == xdr.LedgerEntryChangeTypeLedgerEntryState {
			if !hasBefore {
				hasBefore = true
				before = seq
			}
			continue
		}
		if allow(c.kind) {
			tc := ttlChange{
				kind:      c.kind,
				keyHash:   ttlHash,
				liveUntil: seq,
				hasBefore: hasBefore,
				before:    before,
			}
			result = &tc
		}
	}
	return result
}

// buildTTLKeyOwners maps the SHA-256 hash of every non-TTL ledger key seen in
// changes to its human-readable label so TTL failure output identifies the
// contract data or code entry each TTL belongs to.
func buildTTLKeyOwners(changes []ledgerChange) map[xdr.Hash]string {
	owners := make(map[xdr.Hash]string)
	for _, c := range changes {
		if c.entryType == xdr.LedgerEntryTypeTtl {
			continue
		}
		owners[c.keyHash] = c.label
	}
	return owners
}

func describeTTLChanges(changes []ledgerChange) string {
	owners := buildTTLKeyOwners(changes)
	var (
		list    []ttlChange
		befores = make(map[xdr.Hash]uint32)
	)
	for _, c := range changes {
		if c.entryType != xdr.LedgerEntryTypeTtl || c.entry == nil || c.entry.Data.Ttl == nil {
			continue
		}
		ttl := c.entry.Data.Ttl
		seq := uint32(ttl.LiveUntilLedgerSeq)
		if c.kind == xdr.LedgerEntryChangeTypeLedgerEntryState {
			if _, seen := befores[ttl.KeyHash]; !seen {
				befores[ttl.KeyHash] = seq
			}
		}
		tc := ttlChange{
			kind:      c.kind,
			keyHash:   ttl.KeyHash,
			owner:     owners[ttl.KeyHash],
			liveUntil: seq,
		}
		if b, seen := befores[ttl.KeyHash]; seen && c.kind != xdr.LedgerEntryChangeTypeLedgerEntryState {
			tc.hasBefore = true
			tc.before = b
		}
		list = append(list, tc)
	}
	if len(list) == 0 {
		return "the transaction meta carries no TTL ledger entry changes"
	}

	var b strings.Builder
	fmt.Fprintf(&b, "TTL changes present (%d):\n", len(list))
	for i, tc := range list {
		ownerDesc := ""
		if tc.owner != "" {
			ownerDesc = " (" + tc.owner + ")"
		}
		if tc.hasBefore {
			fmt.Fprintf(&b, "  [%d] %-8s ttl %s%s — live until ledger %d (was %d)\n",
				i, changeKindLabel(tc.kind), hex.EncodeToString(tc.keyHash[:]), ownerDesc, tc.liveUntil, tc.before)
		} else {
			fmt.Fprintf(&b, "  [%d] %-8s ttl %s%s — live until ledger %d\n",
				i, changeKindLabel(tc.kind), hex.EncodeToString(tc.keyHash[:]), ownerDesc, tc.liveUntil)
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
