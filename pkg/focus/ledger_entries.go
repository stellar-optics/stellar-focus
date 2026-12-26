package focus

import (
	"bytes"
	"container/list"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/stellar/go-stellar-sdk/amount"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
)

// ledgerKeyCacheCapacity bounds each memoization cache in this file so long
// fuzz or benchmark runs that touch millions of distinct keys keep memory flat.
const ledgerKeyCacheCapacity = 1024

type keyCacheEntry[V any] struct {
	key  string
	val  V
	elem *list.Element
}

// boundedKeyCache is a small dependency-free LRU keyed by string.
type boundedKeyCache[V any] struct {
	mu       sync.Mutex
	capacity int
	order    *list.List
	entries  map[string]*keyCacheEntry[V]
}

func newBoundedKeyCache[V any](capacity int) *boundedKeyCache[V] {
	return &boundedKeyCache[V]{
		capacity: capacity,
		order:    list.New(),
		entries:  make(map[string]*keyCacheEntry[V]),
	}
}

func (c *boundedKeyCache[V]) get(key string) (V, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[key]
	if !ok {
		var zero V
		return zero, false
	}
	c.order.MoveToFront(entry.elem)
	return entry.val, true
}

func (c *boundedKeyCache[V]) put(key string, val V) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.capacity <= 0 {
		return
	}
	if entry, ok := c.entries[key]; ok {
		entry.val = val
		c.order.MoveToFront(entry.elem)
		return
	}
	entry := &keyCacheEntry[V]{key: key, val: val}
	entry.elem = c.order.PushFront(entry)
	c.entries[key] = entry
	for len(c.entries) > c.capacity {
		oldest := c.order.Back()
		if oldest == nil {
			break
		}
		evicted, ok := oldest.Value.(*keyCacheEntry[V])
		c.order.Remove(oldest)
		if !ok {
			continue
		}
		delete(c.entries, evicted.key)
	}
}

func (c *boundedKeyCache[V]) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.order.Init()
	c.entries = make(map[string]*keyCacheEntry[V])
}

func (c *boundedKeyCache[V]) length() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.entries)
}

// ledgerKeyCache stores canonical binary XDR, not xdr.LedgerKey: the union
// arms of a decoded key are pointers, so caching the struct would let a caller
// that mutates one result corrupt every later lookup. Cached bytes are
// immutable and unmarshaled fresh on every hit.
var (
	ledgerKeyCache   = newBoundedKeyCache[[]byte](ledgerKeyCacheCapacity)
	resolvedKeyCache = newBoundedKeyCache[ledgerKey](ledgerKeyCacheCapacity)
)

// Ledger entry assertions read the ledger changes a transaction carries in its
// meta: the entries it created, modified and deleted. An envelope assertion
// checks what the transaction was asked to do; these check what it did to the
// ledger, which is usually the property a test actually wants to pin down.
//
// The raw changes are flattened and sanitised once, in ledgerChanges, before
// any assertion looks at them. The generated XDR accessors panic when a union
// arm is missing, so all touching of generated types happens behind guard, and
// the assertions themselves only read the sanitised form.

// ledgerChange is one sanitised LedgerEntryChange.
//
// Identity is reduced to strings — a canonical key id, the account address and
// a canonical asset label — so the assertions can match without calling
// generated accessors, and so a failure listing can be rendered from data that
// was captured safely.
type ledgerChange struct {
	// kind is the protocol change type: created, updated, removed, state or
	// restored.
	kind xdr.LedgerEntryChangeType
	// phase names which part of the transaction produced the change. A plain
	// TransactionMeta has only apply-phase changes; a TransactionResultMeta
	// also carries the fee-phase changes a balance assertion has to count.
	phase changePhase
	// entryType is the kind of ledger entry that changed.
	entryType xdr.LedgerEntryType
	// keyID is the canonical identity of the changed entry, derived from the
	// XDR encoding of its LedgerKey.
	keyID string
	// keyHash is the SHA-256 hash of the XDR-encoded LedgerKey, used to link
	// Soroban TTL entries back to the contract data or code key they cover.
	keyHash xdr.Hash
	// label describes the key for a human, such as
	// "trustline USDC:GA2J… on GCJN…".
	label string
	// account is the strkey account the entry belongs to, when it has one.
	account string
	// asset is the canonical trustline asset label for trustline changes.
	asset string
	// id is the entry's own identifier, for the entry kinds an assertion
	// matches on something other than a whole key: a liquidity pool id in
	// hex, an offer id in decimal, or a data entry's name.
	//
	// It is read from the key rather than the entry, so a removed entry —
	// which carries only a key — is still identifiable. An entry a test
	// always names in full, such as a claimable balance, is matched by keyID
	// instead and needs nothing here.
	id string
	// key is the changed entry's LedgerKey, kept so an entry that was
	// removed — which carries only a key — can still be read by type.
	key xdr.LedgerKey
	// entry is the entry value after (or before, for a state change) the
	// change. It is nil for a removed entry, which carries only a key.
	entry *xdr.LedgerEntry
	// detail renders entry compactly for a failure listing.
	detail string
}

// ledgerKey is a resolved key argument: its canonical identity and a human
// description of it.
type ledgerKey struct {
	keyID string
	label string
}

// AssertEntryCreated checks that the transaction created the ledger entry
// identified by key.
//
// key accepts an xdr.LedgerKey, an xdr.LedgerEntry (whose key is used), or
// either as base64 XDR, raw bytes or a decoded *lens.Value. An entry that was
// restored from the Soroban archival state counts as created, since it is new
// to the live ledger.
func AssertEntryCreated(t TB, meta Value, key Value) bool {
	t.Helper()
	return assertEntryChange(t, "AssertEntryCreated", meta, key,
		xdr.LedgerEntryChangeTypeLedgerEntryCreated)
}

// AssertEntryModified checks that the transaction modified the ledger entry
// identified by key.
//
// It accepts the same key forms as AssertEntryCreated. A modification that
// only changed which entry is sponsored still counts; use
// AssertBalanceChanged or AssertTrustlineModified to pin down the fields that
// changed.
func AssertEntryModified(t TB, meta Value, key Value) bool {
	t.Helper()
	return assertEntryChange(t, "AssertEntryModified", meta, key,
		xdr.LedgerEntryChangeTypeLedgerEntryUpdated)
}

// AssertEntryDeleted checks that the transaction removed the ledger entry
// identified by key.
//
// It accepts the same key forms as AssertEntryCreated.
func AssertEntryDeleted(t TB, meta Value, key Value) bool {
	t.Helper()
	return assertEntryChange(t, "AssertEntryDeleted", meta, key,
		xdr.LedgerEntryChangeTypeLedgerEntryRemoved)
}

// EntryStateTransition names the lifecycle transition an assertion looks for.
type EntryStateTransition int

const (
	// StateCreated asserts the entry was created by the transaction. An entry
	// restored from the Soroban archival state counts as created, since it is
	// new to the live ledger.
	StateCreated EntryStateTransition = iota
	// StateUpdated asserts the entry was modified.
	StateUpdated
	// StateDeleted asserts the entry was removed.
	StateDeleted
)

// String names the transition for a failure headline.
func (s EntryStateTransition) String() string {
	switch s {
	case StateCreated:
		return "created"
	case StateUpdated:
		return "modified"
	case StateDeleted:
		return "deleted"
	default:
		return "changed"
	}
}

// changeKindFor reports the protocol change kind a transition looks for.
func changeKindFor(want EntryStateTransition) xdr.LedgerEntryChangeType {
	switch want {
	case StateCreated:
		return xdr.LedgerEntryChangeTypeLedgerEntryCreated
	case StateUpdated:
		return xdr.LedgerEntryChangeTypeLedgerEntryUpdated
	case StateDeleted:
		return xdr.LedgerEntryChangeTypeLedgerEntryRemoved
	default:
		return xdr.LedgerEntryChangeType(0)
	}
}

// AssertLedgerEntryState checks that the ledger entry identified by key went
// through the given lifecycle transition in the transaction.
//
// key accepts an xdr.LedgerKey, an xdr.LedgerEntry, or either as base64 XDR,
// raw bytes or a decoded *lens.Value. A string that is a G... account address
// names that account's entry.
//
// It reports failure when no change of the wanted kind touched the entry, and
// lists what the transaction did to the ledger instead.
func AssertLedgerEntryState(t TB, meta, key Value, want EntryStateTransition) bool {
	t.Helper()
	const assertion = "AssertLedgerEntryState"

	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return false
	}
	wantKey, ok := resolveLedgerKey(t, assertion, key)
	if !ok {
		return false
	}

	wantKind := changeKindFor(want)
	for _, c := range changes {
		if c.keyID == wantKey.keyID && changeKindSatisfies(c.kind, wantKind) {
			return true
		}
	}

	t.Errorf("%s: no ledger entry was %s for %s\n\n%s",
		assertion, want.String(), wantKey.label, indent(describeChanges(changes)))
	return false
}

// accountAddressKey reports whether v names an account entry by its address,
// and returns that address. A muxed address names its underlying account.
func accountAddressKey(v Value) (string, bool) {
	s, ok := v.(string)
	if !ok {
		return "", false
	}
	vb, err := strkey.Version(s)
	if err != nil {
		return "", false
	}
	if vb != strkey.VersionByteAccountID {
		return "", false
	}
	return s, true
}

// accountLedgerKey builds the account LedgerKey an address names.
func accountLedgerKey(addr string) (xdr.LedgerKey, error) {
	aid, err := xdr.AddressToAccountId(addr)
	if err != nil {
		return xdr.LedgerKey{}, fmt.Errorf("%q is not a valid account address: %w", addr, err)
	}
	return xdr.LedgerKey{
		Type:    xdr.LedgerEntryTypeAccount,
		Account: &xdr.LedgerKeyAccount{AccountId: aid},
	}, nil
}

// AssertLedgerKeyEqual compares two ledger keys structurally.
//
// Both sides accept the same forms as the other assertions: an xdr.LedgerKey,
// base64 XDR, raw bytes or a decoded *lens.Value. The failure names the field
// of the key that differs rather than the two base64 strings.
//
// A key built by pkg/ledgerkey can be compared directly against one read out
// of a transaction meta or captured fixture.
func AssertLedgerKeyEqual(t TB, want, got Value) bool {
	t.Helper()
	return assertEqual(t, "AssertLedgerKeyEqual", "LedgerKey", want, got)
}

// AssertLedgerEntriesEqual compares two ledger entries.
func AssertLedgerEntriesEqual(t TB, want, got Value, opts ...Option) bool {
	t.Helper()
	return assertEqual(t, "AssertLedgerEntriesEqual", "LedgerEntry", want, got, opts...)
}

// AssertOperationsEqual compares two operations.
func AssertOperationsEqual(t TB, want, got Value, opts ...Option) bool {
	t.Helper()
	return assertEqual(t, "AssertOperationsEqual", "Operation", want, got, opts...)
}

// assertEntryChange is the shared implementation behind the three ledger
// entry assertions.
func assertEntryChange(t TB, assertion string, meta, key Value, want xdr.LedgerEntryChangeType) bool {
	t.Helper()

	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return false
	}
	wantKey, ok := resolveLedgerKey(t, assertion, key)
	if !ok {
		return false
	}

	for _, c := range changes {
		if c.keyID == wantKey.keyID && changeKindSatisfies(c.kind, want) {
			return true
		}
	}

	if want == xdr.LedgerEntryChangeTypeLedgerEntryCreated {
		t.Errorf("%s: no ledger entry was %s for %s\n\n%s",
			assertion, changeVerb(want), wantKey.label, indent(describeCreatedVsRestored(changes)))
		return false
	}

	t.Errorf("%s: no ledger entry was %s for %s\n\n%s",
		assertion, changeVerb(want), wantKey.label, indent(describeChanges(changes)))
	return false
}

// AssertEntryRestored checks that the transaction explicitly restored the
// archived ledger entry identified by key (LedgerEntryChangeTypeRestored).
//
// Unlike AssertEntryCreated, which treats restored entries as new to the live
// ledger, this assertion passes only for entries carrying a Restored change —
// whether from an explicit RestoreFootprintOp or Protocol 23 automatic
// restoration in InvokeHostFunction.
func AssertEntryRestored(t TB, meta, key Value) bool {
	t.Helper()
	const assertion = "AssertEntryRestored"

	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return false
	}
	wantKey, ok := resolveLedgerKey(t, assertion, key)
	if !ok {
		return false
	}

	for _, c := range changes {
		if c.keyID == wantKey.keyID && c.kind == xdr.LedgerEntryChangeTypeLedgerEntryRestored {
			return true
		}
	}

	t.Errorf("%s: no ledger entry was restored for %s\n\n%s",
		assertion, wantKey.label, indent(describeCreatedVsRestored(changes)))
	return false
}

// AssertNoEntriesRestored checks that the transaction restored no archived
// ledger entries.
func AssertNoEntriesRestored(t TB, meta Value) bool {
	t.Helper()
	const assertion = "AssertNoEntriesRestored"

	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return false
	}

	var restored []ledgerChange
	for _, c := range changes {
		if c.kind == xdr.LedgerEntryChangeTypeLedgerEntryRestored {
			restored = append(restored, c)
		}
	}
	if len(restored) == 0 {
		return true
	}

	owners := buildTTLKeyOwners(changes)
	showPhase := changesSpanPhases(changes)
	var b strings.Builder
	fmt.Fprintf(&b, "restored entries present (%d):\n", len(restored))
	for i, c := range restored {
		fmt.Fprintf(&b, "  [%d] %s%s", i, phaseColumn(showPhase, c.phase), formatChangeLabel(c, owners))
		if c.detail != "" {
			fmt.Fprintf(&b, " — %s", c.detail)
		}
		b.WriteString("\n")
	}
	t.Errorf("%s: transaction restored %d archived entry(ies), want none\n\n%s",
		assertion, len(restored), indent(strings.TrimRight(b.String(), "\n")))
	return false
}

// AssertRestoredTTL checks that the transaction restored the TTL entry
// associated with key with LiveUntilLedgerSeq equal to wantLiveUntil.
//
// key may be a contract data/code LedgerKey (whose TTL key hash is computed
// automatically) or a TTL LedgerKey directly.
func AssertRestoredTTL(t TB, meta, key Value, wantLiveUntil uint32) bool {
	t.Helper()
	const assertion = "AssertRestoredTTL"

	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return false
	}
	ttlHash, targetLabel, ok := resolveTTLKeyHash(t, assertion, key)
	if !ok {
		return false
	}

	var (
		found   bool
		gotLive uint32
	)
	if !guard(t, assertion, func() {
		for _, c := range changes {
			if c.kind != xdr.LedgerEntryChangeTypeLedgerEntryRestored ||
				c.entryType != xdr.LedgerEntryTypeTtl ||
				c.entry == nil || c.entry.Data.Ttl == nil {
				continue
			}
			if c.entry.Data.Ttl.KeyHash == ttlHash {
				gotLive = uint32(c.entry.Data.Ttl.LiveUntilLedgerSeq)
				found = true
			}
		}
	}) {
		return false
	}

	if found && gotLive == wantLiveUntil {
		return true
	}

	if found {
		t.Errorf("%s: restored TTL for %s (%s) is live until ledger %d, want %d\n\n%s",
			assertion, targetLabel, hex.EncodeToString(ttlHash[:]), gotLive, wantLiveUntil,
			indent(describeTTLChanges(changes)))
		return false
	}

	t.Errorf("%s: no restored TTL entry found for %s (%s)\n\n%s",
		assertion, targetLabel, hex.EncodeToString(ttlHash[:]),
		indent(describeTTLChanges(changes)))
	return false
}

// changeKindSatisfies reports whether a change of kind got satisfies an
// assertion looking for want.
//
// The one asymmetry is restoration: a restored entry is new to the live
// ledger, so it answers a creation assertion.
func changeKindSatisfies(got, want xdr.LedgerEntryChangeType) bool {
	if got == want {
		return true
	}
	return want == xdr.LedgerEntryChangeTypeLedgerEntryCreated &&
		got == xdr.LedgerEntryChangeTypeLedgerEntryRestored
}

// changeVerb names the change an assertion looks for, for failure messages.
func changeVerb(kind xdr.LedgerEntryChangeType) string {
	switch kind {
	case xdr.LedgerEntryChangeTypeLedgerEntryCreated:
		return "created"
	case xdr.LedgerEntryChangeTypeLedgerEntryUpdated:
		return "modified"
	case xdr.LedgerEntryChangeTypeLedgerEntryRemoved:
		return "deleted"
	default:
		return "changed"
	}
}

// changePhase names the part of a transaction that produced a ledger change.
//
// The protocol applies a transaction in phases: the fee is charged before the
// operations run, the operations apply, and a Soroban refund is processed
// afterwards. A plain TransactionMeta records only the apply phase, while a
// TransactionResultMeta also records the fee phases — which is exactly where
// the XLM a transaction was charged shows up.
type changePhase int

const (
	// phaseApply is a change produced by the transaction's operations.
	phaseApply changePhase = iota
	// phaseFee is a change produced by charging the inclusion fee.
	phaseFee
	// phasePostApplyFee is a change produced by a post-apply fee adjustment,
	// such as a Soroban refundable resource fee refund.
	phasePostApplyFee
)

// String names a phase for a failure listing.
func (p changePhase) String() string {
	switch p {
	case phaseFee:
		return "fee"
	case phasePostApplyFee:
		return "post-fee"
	default:
		return "apply"
	}
}

// ledgerChanges decodes a meta and returns every ledger entry change it
// carries, in the order the protocol applied them, with fees included.
func ledgerChanges(t TB, assertion string, meta Value) ([]ledgerChange, bool) {
	t.Helper()
	return ledgerChangesWith(t, assertion, meta)
}

// ledgerChangesWith decodes a meta and returns every ledger entry change it
// carries.
//
// It accepts a TransactionMeta, a TransactionResultMeta or a
// TransactionResultMetaV1, in any of the forms a Value takes. A result meta
// also carries the fee-phase changes, which are included by default; pass
// ExcludeFees to look at the apply phase alone.
func ledgerChangesWith(t TB, assertion string, meta Value, opts ...Option) ([]ledgerChange, bool) {
	t.Helper()

	c := newConfig(opts...)

	var (
		decoded *decodedMeta
		err     error
	)
	if !guard(t, assertion, func() { decoded, err = decodeMeta(meta) }) {
		return nil, false
	}
	if err != nil {
		t.Errorf("%s: meta could not be read: %v", assertion, err)
		return nil, false
	}

	var out []ledgerChange
	if !guard(t, assertion, func() {
		out = decoded.changes(c)
	}) {
		return nil, false
	}
	return out, true
}

// decodedMeta is a meta argument reduced to the form its changes come from.
type decodedMeta struct {
	// transaction is set for a plain TransactionMeta.
	transaction *xdr.TransactionMeta
	// resultV0 is set for a TransactionResultMeta.
	resultV0 *xdr.TransactionResultMeta
	// resultV1 is set for a TransactionResultMetaV1.
	resultV1 *xdr.TransactionResultMetaV1
}

// decodeMeta accepts a meta in every form a test holds one in.
func decodeMeta(v Value) (*decodedMeta, error) {
	switch val := v.(type) {
	case xdr.TransactionMeta:
		return &decodedMeta{transaction: &val}, nil
	case *xdr.TransactionMeta:
		if val == nil {
			return nil, fmt.Errorf("value is a nil *xdr.TransactionMeta")
		}
		return &decodedMeta{transaction: val}, nil
	case xdr.TransactionResultMeta:
		return &decodedMeta{resultV0: &val}, nil
	case *xdr.TransactionResultMeta:
		if val == nil {
			return nil, fmt.Errorf("value is a nil *xdr.TransactionResultMeta")
		}
		return &decodedMeta{resultV0: val}, nil
	case xdr.TransactionResultMetaV1:
		return &decodedMeta{resultV1: &val}, nil
	case *xdr.TransactionResultMetaV1:
		if val == nil {
			return nil, fmt.Errorf("value is a nil *xdr.TransactionResultMetaV1")
		}
		return &decodedMeta{resultV1: val}, nil
	case lens.Value:
		return decodeMeta(&val)
	case *lens.Value:
		if val == nil {
			return nil, fmt.Errorf("value is a nil *lens.Value")
		}
		if val.Type != "TransactionMeta" {
			return nil, fmt.Errorf(
				"value is a %s, want a TransactionMeta, a TransactionResultMeta or a "+
					"TransactionResultMetaV1", val.Type)
		}
		m, ok := val.Raw.(*xdr.TransactionMeta)
		if !ok {
			return nil, fmt.Errorf("decoded %s value does not hold a TransactionMeta", val.Type)
		}
		return &decodedMeta{transaction: m}, nil
	}

	raw, err := rawXDRBytes(v)
	if err != nil {
		return nil, err
	}

	// A TransactionResultMetaV1 shares a prefix with the V0 form, and the XDR
	// decoder does not reject trailing bytes, so the V1 form is tried first and
	// every candidate has to consume the whole input.
	var resultV1 xdr.TransactionResultMetaV1
	if decodesExactly(raw, &resultV1) {
		return &decodedMeta{resultV1: &resultV1}, nil
	}
	var resultV0 xdr.TransactionResultMeta
	if decodesExactly(raw, &resultV0) {
		return &decodedMeta{resultV0: &resultV0}, nil
	}
	var txMeta xdr.TransactionMeta
	if decodesExactly(raw, &txMeta) {
		return &decodedMeta{transaction: &txMeta}, nil
	}
	return nil, fmt.Errorf(
		"value is not a valid TransactionMeta, TransactionResultMeta or TransactionResultMetaV1; " +
			"pass one of those as base64 XDR, raw bytes or the xdr value")
}

// decodesExactly reports whether raw is exactly one encoded value, with no
// trailing bytes left over.
func decodesExactly[T interface {
	UnmarshalBinary([]byte) error
	MarshalBinary() ([]byte, error)
}](raw []byte, out T) bool {
	if err := out.UnmarshalBinary(raw); err != nil {
		return false
	}
	encoded, err := out.MarshalBinary()
	return err == nil && bytes.Equal(encoded, raw)
}

// changes returns the meta's ledger changes in protocol order.
func (d *decodedMeta) changes(c *config) []ledgerChange {
	switch {
	case d.resultV1 != nil:
		var out []ledgerChange
		if c.feesIncluded(true) {
			out = append(out, sanitiseChangesWithPhase(d.resultV1.FeeProcessing, phaseFee)...)
		}
		out = append(out, sanitiseChangesWithPhase(metaChanges(&d.resultV1.TxApplyProcessing), phaseApply)...)
		if c.feesIncluded(true) {
			out = append(out, sanitiseChangesWithPhase(d.resultV1.PostTxApplyFeeProcessing, phasePostApplyFee)...)
		}
		return out
	case d.resultV0 != nil:
		var out []ledgerChange
		if c.feesIncluded(true) {
			out = append(out, sanitiseChangesWithPhase(d.resultV0.FeeProcessing, phaseFee)...)
		}
		out = append(out, sanitiseChangesWithPhase(metaChanges(&d.resultV0.TxApplyProcessing), phaseApply)...)
		return out
	default:
		return sanitiseChangesWithPhase(metaChanges(d.transaction), phaseApply)
	}
}

// metaChanges flattens the ledger entry changes of every meta version, in
// protocol order.
func metaChanges(m *xdr.TransactionMeta) []xdr.LedgerEntryChange {
	var out []xdr.LedgerEntryChange
	switch m.V {
	case 0:
		if m.Operations != nil {
			for _, op := range *m.Operations {
				out = append(out, op.Changes...)
			}
		}
	case 1:
		if m.V1 != nil {
			out = append(out, m.V1.TxChanges...)
			for _, op := range m.V1.Operations {
				out = append(out, op.Changes...)
			}
		}
	case 2:
		if m.V2 != nil {
			out = append(out, m.V2.TxChangesBefore...)
			for _, op := range m.V2.Operations {
				out = append(out, op.Changes...)
			}
			out = append(out, m.V2.TxChangesAfter...)
		}
	case 3:
		if m.V3 != nil {
			out = append(out, m.V3.TxChangesBefore...)
			for _, op := range m.V3.Operations {
				out = append(out, op.Changes...)
			}
			out = append(out, m.V3.TxChangesAfter...)
		}
	case 4:
		if m.V4 != nil {
			out = append(out, m.V4.TxChangesBefore...)
			for _, op := range m.V4.Operations {
				out = append(out, op.Changes...)
			}
			out = append(out, m.V4.TxChangesAfter...)
		}
	}
	return out
}

// sanitiseChangesWithPhase converts raw changes into the form the assertions
// read, tagging each with the phase that produced it. Changes whose key cannot
// be established are skipped rather than failing the whole assertion, since a
// single unknown arm should not hide the changes that are understandable.
func sanitiseChangesWithPhase(raw []xdr.LedgerEntryChange, phase changePhase) []ledgerChange {
	out := make([]ledgerChange, 0, len(raw))
	for _, ch := range raw {
		lc, ok := sanitiseChange(ch)
		if !ok {
			continue
		}
		lc.phase = phase
		out = append(out, lc)
	}
	return out
}

// sanitiseChange converts one raw change. It calls generated accessors, so it
// must run behind guard.
func sanitiseChange(ch xdr.LedgerEntryChange) (ledgerChange, bool) {
	key, err := ch.LedgerKey()
	if err != nil {
		return ledgerChange{}, false
	}
	id, hash, err := ledgerKeyIDAndHash(key)
	if err != nil {
		return ledgerChange{}, false
	}

	out := ledgerChange{
		kind:      ch.Type,
		key:       key,
		entryType: key.Type,
		keyID:     id,
		keyHash:   hash,
		label:     describeLedgerKey(key),
	}
	switch key.Type {
	case xdr.LedgerEntryTypeAccount:
		if key.Account != nil {
			out.account = key.Account.AccountId.Address()
		}
	case xdr.LedgerEntryTypeTrustline:
		if key.TrustLine != nil {
			out.account = key.TrustLine.AccountId.Address()
			out.asset = describeTrustLineAsset(key.TrustLine.Asset)
		}
	case xdr.LedgerEntryTypeOffer:
		if key.Offer != nil {
			out.account = key.Offer.SellerId.Address()
			out.id = strconv.FormatInt(int64(key.Offer.OfferId), 10)
		}
	case xdr.LedgerEntryTypeData:
		if key.Data != nil {
			out.account = key.Data.AccountId.Address()
			out.id = string(key.Data.DataName)
		}
	case xdr.LedgerEntryTypeLiquidityPool:
		if key.LiquidityPool != nil {
			out.id = describePoolID(key.LiquidityPool.LiquidityPoolId)
		}
	}

	switch ch.Type {
	case xdr.LedgerEntryChangeTypeLedgerEntryCreated:
		out.entry = ch.Created
	case xdr.LedgerEntryChangeTypeLedgerEntryUpdated:
		out.entry = ch.Updated
	case xdr.LedgerEntryChangeTypeLedgerEntryState:
		out.entry = ch.State
	case xdr.LedgerEntryChangeTypeLedgerEntryRestored:
		out.entry = ch.Restored
	}
	if out.entry != nil {
		out.detail = describeLedgerEntry(out.entry)
	}
	return out, true
}

// resolveLedgerKey coerces a key argument and reports a test failure when it
// cannot.
func resolveLedgerKey(t TB, assertion string, v Value) (ledgerKey, bool) {
	t.Helper()
	return resolveLedgerKeyArg(t, assertion, "key", v)
}

func resolveLedgerKeyArg(t TB, assertion, arg string, v Value) (ledgerKey, bool) {
	t.Helper()

	if s, ok := v.(string); ok {
		s = strings.TrimSpace(s)
		if lk, ok := resolvedKeyCache.get(s); ok {
			return lk, true
		}
	}

	var (
		out ledgerKey
		err error
	)
	if !guard(t, assertion, func() {
		var key xdr.LedgerKey
		if addr, ok := accountAddressKey(v); ok {
			key, err = accountLedgerKey(addr)
			if err != nil {
				return
			}
		} else {
			key, err = coerceLedgerKey(v)
			if err != nil {
				return
			}
		}
		out.keyID, err = ledgerKeyID(key)
		if err != nil {
			return
		}
		out.label = describeLedgerKey(key)
		if s, ok := v.(string); ok {
			resolvedKeyCache.put(strings.TrimSpace(s), out)
		}
	}) {
		return ledgerKey{}, false
	}
	if err != nil {
		t.Errorf("%s: %s could not be read: %v", assertion, arg, err)
		return ledgerKey{}, false
	}
	return out, true
}

// cacheLedgerKey stores key's canonical binary XDR under base64 key val.
func cacheLedgerKey(val string, key xdr.LedgerKey) {
	if raw, err := key.MarshalBinary(); err == nil {
		ledgerKeyCache.put(val, raw)
	}
}

// coerceLedgerKey accepts a LedgerKey or a LedgerEntry in every form this
// package usually takes: the xdr type, base64 XDR, raw bytes or a decoded
// *lens.Value.
func coerceLedgerKey(v Value) (xdr.LedgerKey, error) {
	switch val := v.(type) {
	case xdr.LedgerKey:
		return val, nil
	case *xdr.LedgerKey:
		if val == nil {
			return xdr.LedgerKey{}, fmt.Errorf("value is a nil *xdr.LedgerKey")
		}
		return *val, nil
	case xdr.LedgerEntry:
		return val.LedgerKey()
	case *xdr.LedgerEntry:
		if val == nil {
			return xdr.LedgerKey{}, fmt.Errorf("value is a nil *xdr.LedgerEntry")
		}
		return val.LedgerKey()
	case string:
		val = strings.TrimSpace(val)
		if raw, ok := ledgerKeyCache.get(val); ok {
			var cached xdr.LedgerKey
			if err := cached.UnmarshalBinary(raw); err == nil {
				return cached, nil
			}
		}
		var key xdr.LedgerKey
		if err := xdr.SafeUnmarshalBase64(val, &key); err == nil {
			cacheLedgerKey(val, key)
			return key, nil
		}
		var entry xdr.LedgerEntry
		if err := xdr.SafeUnmarshalBase64(val, &entry); err == nil {
			k, err := entry.LedgerKey()
			if err == nil {
				cacheLedgerKey(val, k)
				return k, nil
			}
		}
		decoded, err := coerce(v, "LedgerKey")
		if err != nil {
			return xdr.LedgerKey{}, fmt.Errorf(
				"%w; pass an xdr.LedgerKey, an xdr.LedgerEntry, or their base64 XDR", err)
		}
		k, ok := decoded.Raw.(*xdr.LedgerKey)
		if !ok {
			return xdr.LedgerKey{}, fmt.Errorf(
				"decoded %s value does not hold a LedgerKey", decoded.Type)
		}
		cacheLedgerKey(val, *k)
		return *k, nil
	case []byte:
		var key xdr.LedgerKey
		if err := key.UnmarshalBinary(val); err == nil {
			return key, nil
		}
		var entry xdr.LedgerEntry
		if err := entry.UnmarshalBinary(val); err == nil {
			return entry.LedgerKey()
		}
		decoded, err := coerce(v, "LedgerKey")
		if err != nil {
			return xdr.LedgerKey{}, fmt.Errorf(
				"%w; pass an xdr.LedgerKey, an xdr.LedgerEntry, or their base64 XDR", err)
		}
		k, ok := decoded.Raw.(*xdr.LedgerKey)
		if !ok {
			return xdr.LedgerKey{}, fmt.Errorf(
				"decoded %s value does not hold a LedgerKey", decoded.Type)
		}
		return *k, nil
	case *lens.Value:
		if val == nil {
			return xdr.LedgerKey{}, fmt.Errorf("value is a nil *lens.Value")
		}
		switch val.Type {
		case "LedgerKey":
			key, ok := val.Raw.(*xdr.LedgerKey)
			if !ok {
				return xdr.LedgerKey{}, fmt.Errorf("decoded %s value does not hold a LedgerKey", val.Type)
			}
			return *key, nil
		case "LedgerEntry":
			entry, ok := val.Raw.(*xdr.LedgerEntry)
			if !ok {
				return xdr.LedgerKey{}, fmt.Errorf("decoded %s value does not hold a LedgerEntry", val.Type)
			}
			return entry.LedgerKey()
		default:
			return xdr.LedgerKey{}, fmt.Errorf(
				"value is a %s, want a LedgerKey or a LedgerEntry", val.Type)
		}
	default:
		decoded, err := coerce(v, "LedgerKey")
		if err != nil {
			return xdr.LedgerKey{}, fmt.Errorf(
				"%w; pass an xdr.LedgerKey, an xdr.LedgerEntry, or their base64 XDR", err)
		}
		key, ok := decoded.Raw.(*xdr.LedgerKey)
		if !ok {
			return xdr.LedgerKey{}, fmt.Errorf(
				"decoded %s value does not hold a LedgerKey", decoded.Type)
		}
		return *key, nil
	}
}

// ledgerKeyID reduces a key to a string that is equal exactly when the keys
// are, avoiding a deep comparison with its panicky generated accessors.
func ledgerKeyID(key xdr.LedgerKey) (string, error) {
	id, _, err := ledgerKeyIDAndHash(key)
	return id, err
}

// ledgerKeyIDAndHash encodes a key once, returning both its canonical base64
// identity and the SHA-256 hash used by Soroban TTL entries.
func ledgerKeyIDAndHash(key xdr.LedgerKey) (string, xdr.Hash, error) {
	raw, err := key.MarshalBinary()
	if err != nil {
		return "", xdr.Hash{}, fmt.Errorf("encoding the ledger key: %w", err)
	}
	return base64.StdEncoding.EncodeToString(raw), xdr.Hash(sha256.Sum256(raw)), nil
}

// describeCreatedVsRestored lists restored and created entries in separate
// sections so developers do not confuse Protocol 23 automatic restoration with
// newly created entries. When no restored entries are present, it falls back
// to the standard describeChanges output.
func describeCreatedVsRestored(changes []ledgerChange) string {
	var created, restored []ledgerChange
	for _, c := range changes {
		switch c.kind {
		case xdr.LedgerEntryChangeTypeLedgerEntryCreated:
			created = append(created, c)
		case xdr.LedgerEntryChangeTypeLedgerEntryRestored:
			restored = append(restored, c)
		}
	}
	if len(restored) == 0 {
		return describeChanges(changes)
	}

	owners := buildTTLKeyOwners(changes)
	showPhase := changesSpanPhases(changes)
	var b strings.Builder
	if len(created) > 0 {
		fmt.Fprintf(&b, "created entries (%d):\n", len(created))
		for i, c := range created {
			fmt.Fprintf(&b, "  [%d] %s%-8s %s", i, phaseColumn(showPhase, c.phase), "created",
				formatChangeLabel(c, owners))
			if c.detail != "" {
				fmt.Fprintf(&b, " — %s", c.detail)
			}
			b.WriteString("\n")
		}
	} else {
		b.WriteString("created entries (0): none\n")
	}
	fmt.Fprintf(&b, "restored entries (%d):\n", len(restored))
	for i, c := range restored {
		fmt.Fprintf(&b, "  [%d] %s%-8s %s", i, phaseColumn(showPhase, c.phase), "restored",
			formatChangeLabel(c, owners))
		if c.detail != "" {
			fmt.Fprintf(&b, " — %s", c.detail)
		}
		b.WriteString("\n")
	}
	b.WriteString("\n")
	b.WriteString(describeChanges(changes))
	return strings.TrimRight(b.String(), "\n")
}

func formatChangeLabel(c ledgerChange, owners map[xdr.Hash]string) string {
	if c.entryType == xdr.LedgerEntryTypeTtl && c.entry != nil && c.entry.Data.Ttl != nil {
		if owner, ok := owners[c.entry.Data.Ttl.KeyHash]; ok {
			return fmt.Sprintf("%s (%s)", c.label, owner)
		}
	}
	return c.label
}

// describeChanges renders the changes present, so a failed lookup shows what
// the transaction did instead of only what was wanted.
func describeChanges(changes []ledgerChange) string {
	if len(changes) == 0 {
		return "the transaction meta carries no ledger entry changes"
	}

	showPhase := changesSpanPhases(changes)
	var b strings.Builder
	fmt.Fprintf(&b, "ledger changes present (%d):\n", len(changes))
	for i, c := range changes {
		fmt.Fprintf(&b, "  [%d] %s%-8s %s", i, phaseColumn(showPhase, c.phase), changeKindLabel(c.kind), c.label)
		if c.detail != "" {
			fmt.Fprintf(&b, " — %s", c.detail)
		}
		b.WriteString("\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

// changesSpanPhases reports whether a listing holds changes from more than
// the apply phase, which is when naming the phase on every line is worth the
// width.
func changesSpanPhases(changes []ledgerChange) bool {
	for _, c := range changes {
		if c.phase != phaseApply {
			return true
		}
	}
	return false
}

// phaseColumn renders the phase prefix of a change listing line.
func phaseColumn(show bool, phase changePhase) string {
	if !show {
		return ""
	}
	return fmt.Sprintf("%-9s", phase.String())
}

// describeAccountChanges lists only the changes touching one account, so a
// balance or trustline failure names what happened to that account rather than
// to the whole ledger.
func describeAccountChanges(changes []ledgerChange, account string) string {
	matching := make([]ledgerChange, 0, len(changes))
	for _, c := range changes {
		if c.account == account {
			matching = append(matching, c)
		}
	}
	if len(matching) == 0 {
		return "no ledger entry change in this meta touches account " + shorten(account)
	}
	return describeChanges(matching)
}

// changeKindLabel names a change type for a failure listing.
func changeKindLabel(kind xdr.LedgerEntryChangeType) string {
	switch kind {
	case xdr.LedgerEntryChangeTypeLedgerEntryCreated:
		return "created"
	case xdr.LedgerEntryChangeTypeLedgerEntryUpdated:
		return "modified"
	case xdr.LedgerEntryChangeTypeLedgerEntryRemoved:
		return "deleted"
	case xdr.LedgerEntryChangeTypeLedgerEntryState:
		return "before"
	case xdr.LedgerEntryChangeTypeLedgerEntryRestored:
		return "restored"
	default:
		return "changed"
	}
}

// describeLedgerKey renders a key in the terms a developer thinks in:
// "account G…", "trustline USDC:G… on G…", "offer G… #42".
func describeLedgerKey(key xdr.LedgerKey) string {
	switch key.Type {
	case xdr.LedgerEntryTypeAccount:
		if k := key.Account; k != nil {
			return "account " + shorten(k.AccountId.Address())
		}
	case xdr.LedgerEntryTypeTrustline:
		if k := key.TrustLine; k != nil {
			return fmt.Sprintf("trustline %s on %s",
				describeTrustLineAsset(k.Asset), shorten(k.AccountId.Address()))
		}
	case xdr.LedgerEntryTypeOffer:
		if k := key.Offer; k != nil {
			return fmt.Sprintf("offer %s #%d", shorten(k.SellerId.Address()), k.OfferId)
		}
	case xdr.LedgerEntryTypeData:
		if k := key.Data; k != nil {
			return fmt.Sprintf("data %q on %s", string(k.DataName), shorten(k.AccountId.Address()))
		}
	case xdr.LedgerEntryTypeClaimableBalance:
		if k := key.ClaimableBalance; k != nil {
			return "claimable balance " + describeClaimableBalanceID(k.BalanceId)
		}
	case xdr.LedgerEntryTypeLiquidityPool:
		if k := key.LiquidityPool; k != nil {
			return "liquidity pool " + describePoolID(k.LiquidityPoolId)
		}
	case xdr.LedgerEntryTypeContractData:
		if k := key.ContractData; k != nil {
			if addr, err := k.Contract.String(); err == nil {
				return "contract data for " + shorten(addr)
			}
			return "contract data"
		}
	case xdr.LedgerEntryTypeContractCode:
		if k := key.ContractCode; k != nil {
			return "contract code " + hex.EncodeToString(k.Hash[:])
		}
	case xdr.LedgerEntryTypeConfigSetting:
		if k := key.ConfigSetting; k != nil {
			return "config setting " + k.ConfigSettingId.String()
		}
	case xdr.LedgerEntryTypeTtl:
		if k := key.Ttl; k != nil {
			return "ttl " + hex.EncodeToString(k.KeyHash[:])
		}
	}
	return strings.TrimPrefix(key.Type.String(), "LedgerEntryType")
}

// describeClaimableBalanceID renders a claimable balance id, falling back to
// hex when the union holds an unexpected arm.
func describeClaimableBalanceID(id xdr.ClaimableBalanceId) string {
	if v0, ok := id.GetV0(); ok {
		return v0.HexString()
	}
	return id.Type.String()
}

// describeLedgerEntry summarises an entry's state for a failure listing. It is
// deliberately short: the key already says which entry this is.
func describeLedgerEntry(e *xdr.LedgerEntry) string {
	switch e.Data.Type {
	case xdr.LedgerEntryTypeAccount:
		if a := e.Data.Account; a != nil {
			return fmt.Sprintf("balance %s, %d signer(s)",
				amountStroops(a.Balance, " XLM"), len(a.Signers))
		}
	case xdr.LedgerEntryTypeTrustline:
		if tl := e.Data.TrustLine; tl != nil {
			return fmt.Sprintf("balance %s, limit %s",
				amountStroops(tl.Balance, ""), amountStroops(tl.Limit, ""))
		}
	case xdr.LedgerEntryTypeOffer:
		if o := e.Data.Offer; o != nil {
			return fmt.Sprintf("selling %s, buying %s, amount %s",
				o.Selling.StringCanonical(), o.Buying.StringCanonical(), amountStroops(o.Amount, ""))
		}
	case xdr.LedgerEntryTypeData:
		if d := e.Data.Data; d != nil {
			return fmt.Sprintf("value %d byte(s)", len(d.DataValue))
		}
	case xdr.LedgerEntryTypeClaimableBalance:
		if cb := e.Data.ClaimableBalance; cb != nil {
			return "amount " + amountStroops(cb.Amount, "")
		}
	case xdr.LedgerEntryTypeTtl:
		if ttl := e.Data.Ttl; ttl != nil {
			return fmt.Sprintf("live until ledger %d", ttl.LiveUntilLedgerSeq)
		}
	}
	return ""
}

// describeTrustLineAsset renders a trustline asset canonically, so it can be
// compared with a queried asset label as a string.
func describeTrustLineAsset(a xdr.TrustLineAsset) string {
	switch a.Type {
	case xdr.AssetTypeAssetTypeNative:
		return "native"
	case xdr.AssetTypeAssetTypeCreditAlphanum4, xdr.AssetTypeAssetTypeCreditAlphanum12:
		return a.ToAsset().StringCanonical()
	case xdr.AssetTypeAssetTypePoolShare:
		if a.LiquidityPoolId != nil {
			return "pool:" + describePoolID(*a.LiquidityPoolId)
		}
		return "pool share"
	default:
		return fmt.Sprintf("asset type %d", a.Type)
	}
}

// describePoolID renders a liquidity pool id, matching the hex form lens
// shows for the same value.
func describePoolID(id xdr.PoolId) string {
	return hex.EncodeToString(id[:])
}

// amountStroops renders a stroop amount as both the raw integer and the
// seven-decimal form developers read, matching the style used elsewhere in
// the failure messages.
func amountStroops(v xdr.Int64, unit string) string {
	return fmt.Sprintf("%d (%s%s)", int64(v), amount.String(v), unit)
}
