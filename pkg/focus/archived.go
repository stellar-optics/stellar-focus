package focus

import (
	"fmt"
	"sort"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
)

// Archived Soroban entry assertions read the archivedSorobanEntries indices a
// Soroban transaction declares. Protocol 23 lets a contract invocation name
// entries in its read-write footprint that it expects to be archived, and the
// indices say which ones: each is an offset into the read-write footprint.
//
// The indices are a compact way to say "these entries need restoring", and
// they are easy to get wrong — an index that reaches past the read-write
// footprint, or that lands on a read-only key, is malformed and the protocol
// rejects it. These assertions resolve the indices to the keys they name so a
// test can say which entries it expects, rather than counting positions.

// archivedEntry is one archivedSorobanEntries index resolved to the
// read-write footprint key it names.
type archivedEntry struct {
	// index is the value the transaction declared.
	index uint32
	// key is the read-write footprint key the index names.
	key ledgerKey
}

// sorobanDataOfEnvelope returns the Soroban transaction data an envelope
// carries, reading through a fee bump to the inner transaction.
func sorobanDataOfEnvelope(env *xdr.TransactionEnvelope) *xdr.SorobanTransactionData {
	switch {
	case env.V1 != nil:
		return env.V1.Tx.Ext.SorobanData
	case env.FeeBump != nil && env.FeeBump.Tx.InnerTx.V1 != nil:
		return env.FeeBump.Tx.InnerTx.V1.Tx.Ext.SorobanData
	default:
		return nil
	}
}

// archivedEntries resolves an envelope's archivedSorobanEntries indices.
//
// It returns the resolved entries and the problems found. A problem is a
// malformed index — one that is out of range, or one that names a read-only
// footprint key — rather than an assertion failure, so a caller can report
// every bad index at once instead of stopping at the first.
//
// found is false when the envelope carries no Soroban data at all.
func archivedEntries(env *xdr.TransactionEnvelope) (entries []archivedEntry, problems []string, found bool) {
	data := sorobanDataOfEnvelope(env)
	if data == nil {
		return nil, nil, false
	}
	ext, hasIndices := data.Ext.GetResourceExt()
	if !hasIndices {
		return nil, nil, true
	}

	readWrite := data.Resources.Footprint.ReadWrite
	readOnly := data.Resources.Footprint.ReadOnly

	for _, raw := range ext.ArchivedSorobanEntries {
		index := uint64(raw)
		switch {
		case index < uint64(len(readWrite)):
			key := readWrite[index]
			id, err := ledgerKeyID(key)
			if err != nil {
				problems = append(problems, fmt.Sprintf(
					"archived index %d names a key that could not be read: %v", index, err))
				continue
			}
			entries = append(entries, archivedEntry{
				index: uint32(raw),
				key:   ledgerKey{keyID: id, label: describeLedgerKey(key)},
			})
		case index < uint64(len(readWrite)+len(readOnly)):
			problems = append(problems, fmt.Sprintf(
				"archived index %d refers to the read-only footprint key %s; archived entries must "+
					"index the read-write footprint", index,
				describeLedgerKey(readOnly[index-uint64(len(readWrite))])))
		default:
			problems = append(problems, fmt.Sprintf(
				"archived index %d is out of range: the read-write footprint has %d key(s)",
				index, len(readWrite)))
		}
	}
	return entries, problems, true
}

// describeArchivedEntries renders resolved archived entries for a failure
// message.
func describeArchivedEntries(entries []archivedEntry) string {
	if len(entries) == 0 {
		return "the transaction declares no archived entries"
	}

	labels := make([]string, 0, len(entries))
	for _, entry := range entries {
		labels = append(labels, fmt.Sprintf("index %d → %s", entry.index, entry.key.label))
	}
	sort.Strings(labels)

	var b strings.Builder
	fmt.Fprintf(&b, "archived entries declared (%d):\n", len(entries))
	for i, label := range labels {
		fmt.Fprintf(&b, "  [%d] %s", i, label)
		if i < len(labels)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// describeArchivedProblems renders malformed archived indices for a failure
// message.
func describeArchivedProblems(problems []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "malformed archived entry indices (%d):\n", len(problems))
	for i, problem := range problems {
		fmt.Fprintf(&b, "  [%d] %s", i, problem)
		if i < len(problems)-1 {
			b.WriteString("\n")
		}
	}
	return b.String()
}

// AssertArchivedEntries checks that the envelope declares exactly the given
// archived entries.
//
// wantKeys are resolved the way the ledger entry assertions resolve a key: an
// xdr.LedgerKey, an xdr.LedgerEntry, or either as base64 XDR, raw bytes or a
// decoded *lens.Value. The keys are compared as a set against the read-write
// footprint keys the envelope's archivedSorobanEntries indices name, so order
// and duplicates do not matter.
//
// A fee-bump envelope is read through to the inner transaction, which is the
// transaction that carries the footprint.
//
// An index that is out of range, or that names a read-only footprint key, is
// reported as malformed rather than panicking.
func AssertArchivedEntries(t TB, envelope Value, wantKeys ...Value) bool {
	t.Helper()
	const assertion = "AssertArchivedEntries"

	env, _, ok := envelopeFrom(t, assertion, envelope)
	if !ok {
		return false
	}

	var (
		entries  []archivedEntry
		problems []string
		found    bool
	)
	if !guard(t, assertion, func() { entries, problems, found = archivedEntries(env) }) {
		return false
	}
	if !found {
		t.Errorf("%s: this transaction carries no Soroban data, so it declares no archived entries",
			assertion)
		return false
	}
	if len(problems) > 0 {
		t.Errorf("%s: the transaction's archived entry indices are malformed\n\n%s",
			assertion, indent(describeArchivedProblems(problems)))
		return false
	}

	wantSet, ok := resolveLedgerKeySet(t, assertion, "want", wantKeys)
	if !ok {
		return false
	}
	gotSet := make(map[string]string, len(entries))
	for _, entry := range entries {
		gotSet[entry.key.keyID] = entry.key.label
	}

	if len(wantSet) == len(gotSet) {
		same := true
		for id := range wantSet {
			if _, ok := gotSet[id]; !ok {
				same = false
				break
			}
		}
		if same {
			return true
		}
	}

	t.Errorf("%s: archived entries differ\n\n%s\n\n%s",
		assertion, describeKeySetDiff(wantSet, gotSet), describeArchivedEntries(entries))
	return false
}

// AssertNoArchivedEntries checks that the envelope declares no archived
// entries.
//
// A transaction that carries no Soroban data declares none, so it passes. A
// fee-bump envelope is read through to the inner transaction.
//
// Malformed indices are reported even when the wanted set is empty, because a
// transaction that names an entry it cannot address is broken regardless of
// what a test expected.
func AssertNoArchivedEntries(t TB, envelope Value) bool {
	t.Helper()
	const assertion = "AssertNoArchivedEntries"

	env, _, ok := envelopeFrom(t, assertion, envelope)
	if !ok {
		return false
	}

	var (
		entries  []archivedEntry
		problems []string
		found    bool
	)
	if !guard(t, assertion, func() { entries, problems, found = archivedEntries(env) }) {
		return false
	}
	if !found {
		return true
	}
	if len(problems) > 0 {
		t.Errorf("%s: the transaction's archived entry indices are malformed\n\n%s",
			assertion, indent(describeArchivedProblems(problems)))
		return false
	}
	if len(entries) == 0 {
		return true
	}

	t.Errorf("%s: the transaction declares %d archived entr(ies), want none\n\n%s",
		assertion, len(entries), indent(describeArchivedEntries(entries)))
	return false
}

// archivedIndicesOfEnvelope returns the archivedSorobanEntries an envelope
// declares, for rendering. It never panics; a malformed envelope yields no
// indices rather than a crash in a formatter.
func archivedIndicesOfEnvelope(env *xdr.TransactionEnvelope) (indices []uint32) {
	defer func() {
		if recover() != nil {
			indices = nil
		}
	}()

	data := sorobanDataOfEnvelope(env)
	if data == nil {
		return nil
	}
	ext, ok := data.Ext.GetResourceExt()
	if !ok {
		return nil
	}
	indices = make([]uint32, 0, len(ext.ArchivedSorobanEntries))
	for _, index := range ext.ArchivedSorobanEntries {
		indices = append(indices, uint32(index))
	}
	return indices
}

// withArchivedIndices adds the archivedSorobanEntries a Soroban envelope
// declares to its Pretty output.
//
// The generic formatter walks the decoded XDR tree and does not know that an
// index in SorobanResourcesExtV0 names a read-write footprint key, so the
// indices are appended inside the root braces as a line of their own.
func withArchivedIndices(formatted string, decoded *lens.Value) string {
	if decoded == nil || decoded.Type != "TransactionEnvelope" {
		return formatted
	}
	env, ok := decoded.Raw.(*xdr.TransactionEnvelope)
	if !ok || env == nil {
		return formatted
	}
	indices := archivedIndicesOfEnvelope(env)
	if len(indices) == 0 {
		return formatted
	}

	line := fmt.Sprintf("  archivedSorobanEntries: %v", indices)
	closing := strings.LastIndex(formatted, "\n}")
	if closing < 0 {
		return formatted + "\n" + line
	}
	return formatted[:closing] + "\n" + line + formatted[closing:]
}
