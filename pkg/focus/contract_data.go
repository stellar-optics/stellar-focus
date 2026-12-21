package focus

import (
	"fmt"
	"math/big"
	"sort"
	"strings"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// WithDurability makes a contract data assertion read the storage of the
// given durability. Persistent storage is read when the option is not given.
//
//	focus.AssertContractDataChanged(t, meta, contract, "nonce", 1, 2,
//	    focus.WithDurability(xdr.ContractDataDurabilityTemporary))
func WithDurability(d xdr.ContractDataDurability) Option {
	return func(c *config) {
		c.durability = &d
		c.instanceStorage = false
	}
}

// InInstanceStorage makes a contract data assertion read the contract
// instance's storage: the map a contract writes with
// env.storage().instance(), which lives inside the contract instance entry
// (the ContractData entry keyed ScvLedgerKeyContractInstance) rather than in
// an entry of its own.
//
//	focus.AssertContractDataChanged(t, meta, contract, "Admin", oldAdmin, newAdmin,
//	    focus.InInstanceStorage())
func InInstanceStorage() Option {
	return func(c *config) {
		c.instanceStorage = true
		c.durability = nil
	}
}

// WithSpec gives a contract data assertion the contract's specification, so
// a stored struct is compared and described by field name.
//
// Contract storage does not record a value's type, so the struct is
// identified by its field names: a wanted map[string]any, or a stored map
// keyed by symbols, is matched against the structs the specification
// declares. With one found, a failure says which field differs, and each
// field is converted with the type the contract declares — an int for an
// i128 field, a strkey for an address. focus.ContractSpec extracts a
// specification from a compiled contract.
func WithSpec(spec []xdr.ScSpecEntry) Option {
	return func(c *config) { c.spec = spec }
}

// AssertContractDataChanged checks what a transaction did to one contract
// storage key: the value it held before and the value it holds after.
//
// before == nil means the key did not exist and the transaction created it;
// after == nil means the transaction removed it. Otherwise both values must
// match, so "Alice's balance went from 100 to 40" is one call:
//
//	focus.AssertContractDataChanged(t, meta, token,
//	    []any{"Balance", alice}, 100, 40, focus.WithSpec(spec))
//
// contract is the strkey C… address. key and the two values accept an
// xdr.ScVal, or Go values converted the way a contract writes them: a plain
// string is a symbol (a strkey G… or C… string is an address), integers,
// booleans and []byte map to their ScVal counterparts, a []any is a vector
// and a map[string]any is a struct keyed by field name. A base64 ScVal is
// also accepted.
//
// Persistent storage is read unless WithDurability or InInstanceStorage says
// otherwise. WithSpec names the fields of a struct value. Created, updated,
// restored and removed entries are all read, from V0 through V4 metas.
//
// A failure shows the before and after values the transaction actually
// produced, names the struct field that differs, and lists the other storage
// keys of the same contract the transaction changed, so a wrong key or a
// wrong durability is visible at once.
func AssertContractDataChanged(t TB, meta Value, contract string, key Value, before, after Value, opts ...Option) bool {
	t.Helper()
	cfg := newConfig(opts...)
	name := cfg.assertionName("AssertContractDataChanged")

	if before == nil && after == nil {
		t.Errorf("%s: before and after are both nil; pass the value the key held before "+
			"(nil if the transaction created it) and the value it holds after (nil if the "+
			"transaction removed it)", name)
		return false
	}
	contract, ok := contractAddressArg(t, name, contract)
	if !ok {
		return false
	}
	keyVal, err := storageScVal(key)
	if err != nil {
		t.Errorf("%s: key could not be read: %v", name, err)
		return false
	}
	keyID, err := scValID(keyVal)
	if err != nil {
		t.Errorf("%s: key could not be read: %v", name, err)
		return false
	}

	changes, ok := ledgerChanges(t, name, meta)
	if !ok {
		return false
	}
	var transitions []dataTransition
	if !guard(t, name, func() { transitions = contractDataTransitions(changes, contract) }) {
		return false
	}

	spec := newSpecIndex(cfg.spec)
	where := describeStorage(cfg)

	got, others, found := findStorageTransition(transitions, cfg, keyVal, keyID)
	if !found {
		t.Errorf("%s: the transaction did not change %s key %s of contract %s\n\n%s",
			name, where, describeStorageKey(keyVal), shorten(contract),
			indent(describeOtherChanges(spec, contract, others)))
		return false
	}
	var problems []string
	problems = append(problems, compareSide(spec, "before", before, got.before, got.beforeUnknown)...)
	problems = append(problems, compareSide(spec, "after", after, got.after, false)...)
	if len(problems) == 0 {
		return true
	}

	t.Errorf("%s: %s key %s of contract %s did not change as wanted\n%s\n  actual:   %s\n\n%s",
		name, where, describeStorageKey(keyVal), shorten(contract),
		indent(strings.Join(problems, "\n")),
		describeTransitionValues(spec, got),
		indent(describeOtherChanges(spec, contract, others)))
	return false
}

// dataTransition is what one transaction did to one contract storage key.
type dataTransition struct {
	// key and durability identify the entry within the contract.
	key        xdr.ScVal
	durability xdr.ContractDataDurability
	// instance is true for a key in the contract instance's storage map.
	instance bool
	// before and after are the value on either side of the transaction;
	// nil means the key did not exist on that side.
	before, after *xdr.ScVal
	// beforeUnknown is set when the meta has an update with no preceding
	// state record, so the earlier value is not known.
	beforeUnknown bool
	// beforeEntry and afterEntry are the whole ledger entries, kept for the
	// contract instance, whose executable the upgrade assertions read.
	beforeEntry, afterEntry *xdr.LedgerEntry
	// changed is set once the meta records a write, not only a state image.
	changed bool
}

// contractDataTransitions folds the ledger changes of one contract's
// ContractData entries into one before/after transition per entry, in the
// order the entries were first touched. It calls generated accessors, so it
// must run behind guard.
//
// The protocol records an update or removal as a state image of the entry
// followed by the write, and a transaction with several operations can touch
// an entry more than once; the first state image is the value before the
// transaction and the last write the value after it.
func contractDataTransitions(changes []ledgerChange, contract string) []dataTransition {
	byKey := map[string]*dataTransition{}
	var order []string

	for _, c := range changes {
		if c.entryType != xdr.LedgerEntryTypeContractData {
			continue
		}
		lk, ok := c.key.GetContractData()
		if !ok {
			continue
		}
		owner, err := lk.Contract.String()
		if err != nil || owner != contract {
			continue
		}
		tr, seen := byKey[c.keyID]
		if !seen {
			tr = &dataTransition{key: lk.Key, durability: lk.Durability}
			byKey[c.keyID] = tr
			order = append(order, c.keyID)
		}

		value := entryValue(c.entry)
		switch c.kind {
		case xdr.LedgerEntryChangeTypeLedgerEntryState:
			if !seen {
				tr.before, tr.beforeEntry = value, c.entry
				tr.after, tr.afterEntry = value, c.entry
			}
		case xdr.LedgerEntryChangeTypeLedgerEntryRestored:
			// A restored entry existed in the archive; restoring it brings
			// the same value back into the live ledger.
			if !seen {
				tr.before, tr.beforeEntry = value, c.entry
			}
			tr.after, tr.afterEntry = value, c.entry
			tr.changed = true
		case xdr.LedgerEntryChangeTypeLedgerEntryCreated:
			if !seen {
				tr.before, tr.beforeEntry = nil, nil
			}
			tr.after, tr.afterEntry = value, c.entry
			tr.changed = true
		case xdr.LedgerEntryChangeTypeLedgerEntryUpdated:
			if !seen {
				tr.beforeUnknown = true
			}
			tr.after, tr.afterEntry = value, c.entry
			tr.changed = true
		case xdr.LedgerEntryChangeTypeLedgerEntryRemoved:
			tr.after, tr.afterEntry = nil, nil
			tr.changed = true
		}
	}

	out := make([]dataTransition, 0, len(order))
	for _, id := range order {
		if tr := byKey[id]; tr.changed {
			out = append(out, *tr)
		}
	}
	return out
}

// entryValue returns the stored value of a ContractData entry.
func entryValue(e *xdr.LedgerEntry) *xdr.ScVal {
	if e == nil {
		return nil
	}
	data, ok := e.Data.GetContractData()
	if !ok {
		return nil
	}
	v := data.Val
	return &v
}

// isInstanceKey reports whether a storage key is the contract instance key.
func isInstanceKey(v xdr.ScVal) bool {
	return v.Type == xdr.ScValTypeScvLedgerKeyContractInstance
}

// instanceStorageTransitions expands the contract instance's transition into
// one transition per instance storage key whose value changed.
func instanceStorageTransitions(transitions []dataTransition) []dataTransition {
	for _, tr := range transitions {
		if !isInstanceKey(tr.key) {
			continue
		}
		before := instanceStorageMap(tr.before)
		after := instanceStorageMap(tr.after)

		var order []string
		keys := map[string]xdr.ScVal{}
		for _, m := range []map[string]storageItem{before, after} {
			for id, item := range m {
				if _, ok := keys[id]; !ok {
					keys[id] = item.key
					order = append(order, id)
				}
			}
		}
		sort.Strings(order)

		var out []dataTransition
		for _, id := range order {
			b, hadBefore := before[id]
			a, hasAfter := after[id]
			if hadBefore && hasAfter && b.valueID == a.valueID {
				continue
			}
			item := dataTransition{key: keys[id], instance: true, changed: true,
				beforeUnknown: tr.beforeUnknown && !hadBefore}
			if hadBefore {
				v := b.value
				item.before = &v
			}
			if hasAfter {
				v := a.value
				item.after = &v
			}
			out = append(out, item)
		}
		return out
	}
	return nil
}

// storageItem is one entry of an instance storage map.
type storageItem struct {
	key     xdr.ScVal
	value   xdr.ScVal
	valueID string
}

// instanceStorageMap indexes a contract instance value's storage by key.
func instanceStorageMap(v *xdr.ScVal) map[string]storageItem {
	out := map[string]storageItem{}
	if v == nil {
		return out
	}
	instance, ok := v.GetInstance()
	if !ok || instance.Storage == nil {
		return out
	}
	for _, entry := range *instance.Storage {
		id, err := scValID(entry.Key)
		if err != nil {
			continue
		}
		valueID, err := scValID(entry.Val)
		if err != nil {
			continue
		}
		out[id] = storageItem{key: entry.Key, value: entry.Val, valueID: valueID}
	}
	return out
}

// findStorageTransition picks the transition an assertion asked about and
// returns the contract's other changed keys beside it.
func findStorageTransition(
	transitions []dataTransition, cfg *config, key xdr.ScVal, keyID string,
) (dataTransition, []dataTransition, bool) {
	candidates := transitions
	if cfg.instanceStorage && !isInstanceKey(key) {
		candidates = instanceStorageTransitions(transitions)
	}
	durability := xdr.ContractDataDurabilityPersistent
	if cfg.durability != nil {
		durability = *cfg.durability
	}

	var (
		got    dataTransition
		found  bool
		others []dataTransition
	)
	for _, tr := range candidates {
		id, err := scValID(tr.key)
		matches := err == nil && id == keyID &&
			(tr.instance || isInstanceKey(key) || tr.durability == durability)
		if matches && !found {
			got, found = tr, true
			continue
		}
		others = append(others, tr)
	}
	// Under InInstanceStorage the other entries of the contract are still
	// worth listing: the key may live in persistent storage instead.
	if cfg.instanceStorage && !isInstanceKey(key) {
		for _, tr := range transitions {
			if !isInstanceKey(tr.key) {
				others = append(others, tr)
			}
		}
	}
	return got, others, found
}

// compareSide compares one side of a transition with what the test wanted,
// returning a line per problem.
func compareSide(spec *specIndex, side string, want Value, got *xdr.ScVal, unknown bool) []string {
	switch {
	case want == nil && got == nil:
		return nil
	case want == nil:
		verb := "created"
		if side == "after" {
			verb = "removed"
		}
		return []string{fmt.Sprintf("%s: want the key absent (%s by this transaction), got %s",
			side, verb, describeStored(spec, *got))}
	case unknown:
		return []string{fmt.Sprintf("%s: the meta records the write but not the earlier value, "+
			"so %s cannot be checked; pass nil only if the key was created", side, side)}
	case got == nil:
		state := "did not exist before the transaction"
		if side == "after" {
			state = "was removed by the transaction"
		}
		return []string{fmt.Sprintf("%s: want %s, but the key %s",
			side, describeWanted(spec, want, nil), state)}
	}

	diffs, err := diffStored(spec, want, *got)
	if err != nil {
		return []string{fmt.Sprintf("%s: the wanted value could not be read: %v", side, err)}
	}
	if len(diffs) == 0 {
		return nil
	}
	if len(diffs) == 1 && !strings.Contains(diffs[0], ": want ") {
		return []string{side + ": " + diffs[0]}
	}
	lines := []string{fmt.Sprintf("%s: want %s, got %s",
		side, describeWanted(spec, want, got), describeStored(spec, *got))}
	for _, d := range diffs {
		lines = append(lines, "  "+d)
	}
	return lines
}

// diffStored compares a wanted value with a stored one. A struct is compared
// field by field, through the specification when it declares the struct, so
// each difference names its field; anything else is compared as a whole.
func diffStored(spec *specIndex, want Value, got xdr.ScVal) ([]string, error) {
	if st, ok := spec.structFor(want, got); ok {
		return spec.specDiff(st, want, got), nil
	}
	wanted, err := adaptToStored(spec, want, got)
	if err != nil {
		return nil, err
	}
	wantID, err := scValID(wanted)
	if err != nil {
		return nil, err
	}
	gotID, err := scValID(got)
	if err != nil {
		return nil, err
	}
	if wantID == gotID {
		return nil, nil
	}
	if fields := diffSymbolMaps(wanted, got); len(fields) > 0 {
		return fields, nil
	}
	return []string{fmt.Sprintf("want %s, got %s", describeValue(wanted), describeValue(got))}, nil
}

// adaptToStored converts a wanted value using the stored value as the type
// hint: a Go integer takes the stored number's width, so 100 compares equal
// to an i128 holding 100, and a struct's or vector's parts are converted
// the same way, part by part. Anything else converts as storageScVal does.
func adaptToStored(spec *specIndex, want Value, got xdr.ScVal) (xdr.ScVal, error) {
	switch val := want.(type) {
	case map[string]any:
		stored, ok := symbolMap(got)
		if !ok {
			return storageScVal(want)
		}
		names := make([]string, 0, len(val))
		for n := range val {
			names = append(names, n)
		}
		sort.Strings(names)
		entries := make([]xdr.ScMapEntry, 0, len(names))
		for _, n := range names {
			var (
				part xdr.ScVal
				err  error
			)
			if hint, ok := stored[n]; ok {
				part, err = adaptToStored(spec, val[n], hint)
			} else {
				part, err = storageScVal(val[n])
			}
			if err != nil {
				return xdr.ScVal{}, fmt.Errorf("field %s: %w", n, err)
			}
			sym := xdr.ScSymbol(n)
			entries = append(entries, xdr.ScMapEntry{
				Key: xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}, Val: part,
			})
		}
		return scMapValue(entries), nil
	case []any:
		vec, ok := got.GetVec()
		if !ok || vec == nil || len(*vec) != len(val) {
			return storageScVal(want)
		}
		out := make(xdr.ScVec, 0, len(val))
		for i, item := range val {
			part, err := adaptToStored(spec, item, (*vec)[i])
			if err != nil {
				return xdr.ScVal{}, fmt.Errorf("element %d: %w", i, err)
			}
			out = append(out, part)
		}
		return scVecValue(out), nil
	}
	if def, ok := numericSpecType(got.Type); ok && isGoInteger(want) {
		return spec.specScValDef(&xdr.ScSpecTypeDef{Type: def}, want)
	}
	return storageScVal(want)
}

// numericSpecType maps a numeric ScVal type to the spec type that converts a
// Go integer into it.
func numericSpecType(t xdr.ScValType) (xdr.ScSpecType, bool) {
	switch t {
	case xdr.ScValTypeScvU32:
		return xdr.ScSpecTypeScSpecTypeU32, true
	case xdr.ScValTypeScvI32:
		return xdr.ScSpecTypeScSpecTypeI32, true
	case xdr.ScValTypeScvU64:
		return xdr.ScSpecTypeScSpecTypeU64, true
	case xdr.ScValTypeScvI64:
		return xdr.ScSpecTypeScSpecTypeI64, true
	case xdr.ScValTypeScvU128:
		return xdr.ScSpecTypeScSpecTypeU128, true
	case xdr.ScValTypeScvI128:
		return xdr.ScSpecTypeScSpecTypeI128, true
	}
	return 0, false
}

// isGoInteger reports whether v is a Go integer or a *big.Int.
func isGoInteger(v Value) bool {
	switch v.(type) {
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, *big.Int:
		return true
	}
	return false
}

// diffSymbolMaps names the differing fields of two symbol-keyed maps — the
// wire form of a contract struct — so a struct diff names its field even
// without a specification. It returns nil when either value is not one.
func diffSymbolMaps(want, got xdr.ScVal) []string {
	wm, ok := symbolMap(want)
	if !ok {
		return nil
	}
	gm, ok := symbolMap(got)
	if !ok {
		return nil
	}
	names := map[string]bool{}
	for n := range wm {
		names[n] = true
	}
	for n := range gm {
		names[n] = true
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)

	var diffs []string
	for _, n := range sorted {
		w, inWant := wm[n]
		g, inGot := gm[n]
		switch {
		case !inGot:
			diffs = append(diffs, fmt.Sprintf("%s: <missing>", n))
		case !inWant:
			diffs = append(diffs, fmt.Sprintf("%s: <unexpected>", n))
		default:
			wid, err1 := scValID(w)
			gid, err2 := scValID(g)
			if err1 != nil || err2 != nil || wid != gid {
				diffs = append(diffs, fmt.Sprintf("%s: want %s, got %s", n, describeValue(w), describeValue(g)))
			}
		}
	}
	return diffs
}

// symbolMap indexes a map keyed entirely by symbols.
func symbolMap(v xdr.ScVal) (map[string]xdr.ScVal, bool) {
	m, ok := v.GetMap()
	if !ok || m == nil {
		return nil, false
	}
	out := make(map[string]xdr.ScVal, len(*m))
	for _, entry := range *m {
		sym, ok := entry.Key.GetSym()
		if !ok {
			return nil, false
		}
		out[string(sym)] = entry.Val
	}
	return out, true
}

// structFor finds the struct the specification declares for a wanted or a
// stored value, matching on field names. A stored value carries no type, so
// its field names are all there is to go on.
func (s *specIndex) structFor(want Value, got xdr.ScVal) (specType, bool) {
	if s == nil || len(s.cs.Structs) == 0 {
		return specType{}, false
	}
	var names []string
	if m, ok := want.(map[string]any); ok {
		for n := range m {
			names = append(names, n)
		}
	} else if m, ok := symbolMap(got); ok && want == nil {
		for n := range m {
			names = append(names, n)
		}
	} else {
		return specType{}, false
	}
	sort.Strings(names)

	structNames := make([]string, 0, len(s.cs.Structs))
	for n := range s.cs.Structs {
		structNames = append(structNames, n)
	}
	sort.Strings(structNames)
	for _, structName := range structNames {
		st := s.cs.Structs[structName]
		if len(st.Fields) != len(names) {
			continue
		}
		declared := make([]string, 0, len(st.Fields))
		for _, f := range st.Fields {
			declared = append(declared, f.Name)
		}
		sort.Strings(declared)
		if strings.Join(declared, "\x00") == strings.Join(names, "\x00") {
			def := xdr.ScSpecTypeDef{Type: xdr.ScSpecTypeScSpecTypeUdt, Udt: &xdr.ScSpecTypeUdt{Name: structName}}
			return s.resolveType(&def), true
		}
	}
	return specType{}, false
}

// describeStored renders a stored value, by field name when the
// specification declares its struct.
func describeStored(spec *specIndex, v xdr.ScVal) string {
	if st, ok := spec.structFor(nil, v); ok {
		return spec.describeSpecValue(st, v)
	}
	return describeValue(v)
}

// describeWanted renders a wanted value for a failure message, converted
// with the stored value as its type hint when there is one, as the
// comparison converts it.
func describeWanted(spec *specIndex, want Value, hint *xdr.ScVal) string {
	if st, ok := spec.structFor(want, xdr.ScVal{}); ok {
		return spec.describeWantedValue(st, want)
	}
	var (
		v   xdr.ScVal
		err error
	)
	if hint != nil {
		v, err = adaptToStored(spec, want, *hint)
	} else {
		v, err = storageScVal(want)
	}
	if err == nil {
		return describeValue(v)
	}
	return fmt.Sprintf("%v", want)
}

// describeTransitionValues renders what a transition actually did.
func describeTransitionValues(spec *specIndex, tr dataTransition) string {
	side := func(v *xdr.ScVal, unknown bool, absent string) string {
		switch {
		case unknown:
			return "(not recorded in the meta)"
		case v == nil:
			return absent
		default:
			return describeStored(spec, *v)
		}
	}
	return fmt.Sprintf("%s → %s",
		side(tr.before, tr.beforeUnknown, "(absent: created)"),
		side(tr.after, false, "(absent: removed)"))
}

// describeOtherChanges lists the other storage keys of a contract that a
// transaction changed.
func describeOtherChanges(spec *specIndex, contract string, others []dataTransition) string {
	if len(others) == 0 {
		return fmt.Sprintf("the transaction changed no other storage of contract %s", shorten(contract))
	}
	var b strings.Builder
	fmt.Fprintf(&b, "other storage of contract %s changed by this transaction (%d):\n",
		shorten(contract), len(others))
	for _, tr := range others {
		where := durabilityLabel(tr.durability)
		if tr.instance {
			where = "instance"
		}
		key := describeStorageKey(tr.key)
		if isInstanceKey(tr.key) {
			key = "(contract instance)"
		}
		fmt.Fprintf(&b, "  %-10s %s: %s\n", where, key, describeTransitionValues(spec, tr))
	}
	return strings.TrimRight(b.String(), "\n")
}

// describeStorage names the storage an assertion reads, for a headline.
func describeStorage(cfg *config) string {
	switch {
	case cfg.instanceStorage:
		return "instance storage"
	case cfg.durability != nil:
		return durabilityLabel(*cfg.durability)
	default:
		return "persistent"
	}
}

// contractAddressArg validates a strkey contract address argument and
// returns it trimmed.
func contractAddressArg(t TB, assertion, contract string) (string, bool) {
	t.Helper()
	contract = strings.TrimSpace(contract)
	if contract == "" {
		t.Errorf("%s: contract is empty; pass the strkey C… address of the contract", assertion)
		return "", false
	}
	if _, err := strkey.Decode(strkey.VersionByteContract, contract); err != nil {
		t.Errorf("%s: contract %q is not a valid strkey contract address: %v", assertion, contract, err)
		return "", false
	}
	return contract, true
}

// storageScVal converts a storage key or value a test wrote into an ScVal,
// the way a contract writes it: a plain string is a symbol, a strkey G… or
// C… string an address, a []any a vector and a map[string]any a struct
// (a map keyed by field-name symbols, in sorted order, as the Soroban SDK
// encodes one). A base64 ScVal, an xdr.ScVal and the scalar Go types are
// accepted as well.
func storageScVal(v Value) (xdr.ScVal, error) {
	switch val := v.(type) {
	case string:
		if addr, ok := scAddressValue(val); ok {
			return addr, nil
		}
		if decoded, err := coerce(val, "ScVal"); err == nil {
			if sv, ok := decoded.Raw.(*xdr.ScVal); ok {
				return *sv, nil
			}
		}
		sym := xdr.ScSymbol(val)
		return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}, nil
	case []any:
		vec := make(xdr.ScVec, 0, len(val))
		for i, item := range val {
			converted, err := storageScVal(item)
			if err != nil {
				return xdr.ScVal{}, fmt.Errorf("element %d: %w", i, err)
			}
			vec = append(vec, converted)
		}
		return scVecValue(vec), nil
	case map[string]any:
		names := make([]string, 0, len(val))
		for n := range val {
			names = append(names, n)
		}
		sort.Strings(names)
		entries := make([]xdr.ScMapEntry, 0, len(names))
		for _, n := range names {
			converted, err := storageScVal(val[n])
			if err != nil {
				return xdr.ScVal{}, fmt.Errorf("field %s: %w", n, err)
			}
			sym := xdr.ScSymbol(n)
			entries = append(entries, xdr.ScMapEntry{
				Key: xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym},
				Val: converted,
			})
		}
		return scMapValue(entries), nil
	}
	if sv, err := coerceScVal(v); err == nil {
		return sv, nil
	}
	if sv, ok := scVal(v); ok {
		return sv, nil
	}
	return xdr.ScVal{}, fmt.Errorf("unsupported type %T; pass an xdr.ScVal, a Go scalar, "+
		"a []any vector, a map[string]any struct or a base64 ScVal", v)
}
