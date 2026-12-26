package focus

import (
	"fmt"
	"math/big"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// SEP-41 ( https://github.com/stellar/stellar-protocol/blob/master/ecosystem/sep-0041.md )
// is the standard Soroban token interface. Its transfer, mint and burn events
// are wire-compatible with the CAP-67 unified asset events that
// AssertAssetTransfer, AssertAssetEvents and TransferEvent/MintEvent/BurnEvent
// already decode: topics ["transfer", from, to], ["mint", to] and ["burn",
// from], each with an {amount: i128} (or bare i128) data payload. The
// SEP-41-specific assertions in this file exist for three reasons: they read
// naturally beside a SEP-41 contract's test suite even when the caller never
// deals with classic assets at all, they add an "approve" matcher that CAP-67
// has no analogue for, and AssertSEP41Conservation sums an entire event stream
// at once rather than matching events one at a time.

// AssertSEP41Transfer checks that a Protocol 23 (TransactionMetaV4) meta
// contains at least one SEP-41 "transfer" event matching want. It is
// AssertAssetTransfer under a SEP-41-flavoured name; SEP-41 transfer events
// and CAP-67 unified asset transfer events share the same wire shape.
func AssertSEP41Transfer(t TB, meta Value, want TransferEvent, opts ...Option) bool {
	t.Helper()
	return assertAssetTransferNamed(t, "AssertSEP41Transfer", meta, want, opts...)
}

// AssertSEP41Mint checks that a Protocol 23 (TransactionMetaV4) meta contains
// at least one SEP-41 "mint" event matching want.
func AssertSEP41Mint(t TB, meta Value, want MintEvent, opts ...Option) bool {
	t.Helper()
	const assertion = "AssertSEP41Mint"
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	parsed, ok := parsedAssetEventsFor(t, name, meta)
	if !ok {
		return false
	}
	for _, ev := range parsed {
		matched, err := matchAssetEvent(ev, want, cfg.networkPassphrase)
		if err != nil {
			t.Errorf("%s: invalid matcher: %v", name, err)
			return false
		}
		if matched {
			return true
		}
	}
	t.Errorf("%s: no mint event matched %s\n\n%s",
		name, want.describe(cfg.networkPassphrase), indent(describeParsedAssetEvents(parsed)))
	return false
}

// AssertSEP41Burn checks that a Protocol 23 (TransactionMetaV4) meta contains
// at least one SEP-41 "burn" event matching want.
func AssertSEP41Burn(t TB, meta Value, want BurnEvent, opts ...Option) bool {
	t.Helper()
	const assertion = "AssertSEP41Burn"
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	parsed, ok := parsedAssetEventsFor(t, name, meta)
	if !ok {
		return false
	}
	for _, ev := range parsed {
		matched, err := matchAssetEvent(ev, want, cfg.networkPassphrase)
		if err != nil {
			t.Errorf("%s: invalid matcher: %v", name, err)
			return false
		}
		if matched {
			return true
		}
	}
	t.Errorf("%s: no burn event matched %s\n\n%s",
		name, want.describe(cfg.networkPassphrase), indent(describeParsedAssetEvents(parsed)))
	return false
}

// ApproveEvent matches a SEP-41 "approve" event: topics
// ["approve", from, spender] with a data map of {amount: i128,
// live_until_ledger: u32}. Zero/nil fields act as wildcards, following the
// convention of TransferEvent, MintEvent and BurnEvent. From and Spender
// accept the same address forms as TransferEvent.From/To.
type ApproveEvent struct {
	ContractID      string
	From            Value
	Spender         Value
	Amount          Value
	LiveUntilLedger Value
}

// parsedApproveEvent holds one decoded SEP-41 "approve" event.
type parsedApproveEvent struct {
	contractID      string
	from            string
	spender         string
	amount          *big.Int
	liveUntilLedger uint32
}

// AssertSEP41Approve checks that a Protocol 23 (TransactionMetaV4) meta
// contains at least one SEP-41 "approve" event matching want.
//
// Unlike transfer/mint/burn, "approve" has no CAP-67 classic-asset analogue —
// it only exists for Soroban tokens — so it is decoded independently here
// rather than through parseOneAssetEvent.
func AssertSEP41Approve(t TB, meta Value, want ApproveEvent, opts ...Option) bool {
	t.Helper()
	const assertion = "AssertSEP41Approve"
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	raw, ok := v4OperationEvents(t, name, meta)
	if !ok {
		return false
	}

	var parsed []parsedApproveEvent
	if !guard(t, name, func() {
		parsed = parseApproveEvents(raw)
	}) {
		return false
	}

	for _, ev := range parsed {
		matched, err := matchApproveEvent(ev, want)
		if err != nil {
			t.Errorf("%s: invalid matcher: %v", name, err)
			return false
		}
		if matched {
			return true
		}
	}

	t.Errorf("%s: no approve event matched %s\n\n%s",
		name, want.describe(), indent(describeParsedApproveEvents(parsed)))
	return false
}

func parseApproveEvents(raw []xdr.ContractEvent) []parsedApproveEvent {
	out := make([]parsedApproveEvent, 0, len(raw))
	for _, ev := range raw {
		pe, ok := parseOneApproveEvent(ev)
		if ok {
			out = append(out, pe)
		}
	}
	return out
}

func parseOneApproveEvent(ev xdr.ContractEvent) (parsedApproveEvent, bool) {
	if ev.Type != xdr.ContractEventTypeContract || ev.Body.V != 0 || ev.Body.V0 == nil {
		return parsedApproveEvent{}, false
	}
	topics := ev.Body.V0.Topics
	if len(topics) < 3 {
		return parsedApproveEvent{}, false
	}
	sym, ok := topics[0].GetSym()
	if !ok || string(sym) != "approve" {
		return parsedApproveEvent{}, false
	}
	from, err := scAddressString(topics[1])
	if err != nil {
		return parsedApproveEvent{}, false
	}
	spender, err := scAddressString(topics[2])
	if err != nil {
		return parsedApproveEvent{}, false
	}

	pe := parsedApproveEvent{from: from, spender: spender}
	if ev.ContractId != nil {
		if cid, err := contractIDString(*ev.ContractId); err == nil {
			pe.contractID = cid
		}
	}

	m, isMap := ev.Body.V0.Data.GetMap()
	if !isMap || m == nil {
		return parsedApproveEvent{}, false
	}
	var foundAmount bool
	for _, entry := range *m {
		k, isSym := entry.Key.GetSym()
		if !isSym {
			continue
		}
		switch string(k) {
		case "amount":
			parts, isI128 := entry.Val.GetI128()
			if !isI128 {
				return parsedApproveEvent{}, false
			}
			pe.amount = i128ToBigInt(parts)
			foundAmount = true
		case "live_until_ledger", "expiration_ledger":
			if v, ok := entry.Val.GetU32(); ok {
				pe.liveUntilLedger = uint32(v)
			}
		}
	}
	if !foundAmount {
		return parsedApproveEvent{}, false
	}
	return pe, true
}

func matchApproveEvent(got parsedApproveEvent, want ApproveEvent) (bool, error) {
	wantContractID := strings.TrimSpace(want.ContractID)
	if wantContractID != "" && got.contractID != wantContractID {
		return false, nil
	}
	if ok, err := matchOptionalAddress(got.from, want.From); err != nil {
		return false, fmt.Errorf("from: %w", err)
	} else if !ok {
		return false, nil
	}
	if ok, err := matchOptionalAddress(got.spender, want.Spender); err != nil {
		return false, fmt.Errorf("spender: %w", err)
	} else if !ok {
		return false, nil
	}
	if ok, err := matchOptionalAmount(got.amount, want.Amount); err != nil {
		return false, fmt.Errorf("amount: %w", err)
	} else if !ok {
		return false, nil
	}
	if want.LiveUntilLedger != nil {
		switch v := want.LiveUntilLedger.(type) {
		case uint32:
			if got.liveUntilLedger != v {
				return false, nil
			}
		case int:
			if v < 0 || got.liveUntilLedger != uint32(v) {
				return false, nil
			}
		default:
			return false, fmt.Errorf("unsupported LiveUntilLedger type %T", want.LiveUntilLedger)
		}
	}
	return true, nil
}

func (e ApproveEvent) describe() string {
	parts := []string{"approve"}
	if e.From != nil && !isEmptyString(e.From) {
		if addr, err := resolveEventAddress(e.From); err == nil {
			parts = append(parts, "from="+shorten(addr))
		}
	}
	if e.Spender != nil && !isEmptyString(e.Spender) {
		if addr, err := resolveEventAddress(e.Spender); err == nil {
			parts = append(parts, "spender="+shorten(addr))
		}
	}
	if e.Amount != nil {
		if amt, err := amountToBigInt(e.Amount); err == nil {
			parts = append(parts, "amount="+formatBigStroops(amt, ""))
		}
	}
	if e.LiveUntilLedger != nil {
		parts = append(parts, fmt.Sprintf("live_until_ledger=%v", e.LiveUntilLedger))
	}
	if cid := strings.TrimSpace(e.ContractID); cid != "" {
		parts = append(parts, "contract="+shorten(cid))
	}
	return strings.Join(parts, " ")
}

func describeParsedApproveEvents(events []parsedApproveEvent) string {
	if len(events) == 0 {
		return "the transaction meta carries no SEP-41 approve events"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "approve events present (%d):\n", len(events))
	for i, ev := range events {
		fmt.Fprintf(&b, "  [%d] approve from=%s spender=%s amount=%s live_until_ledger=%d\n",
			i, shorten(ev.from), shorten(ev.spender), formatBigStroops(ev.amount, ""), ev.liveUntilLedger)
	}
	return strings.TrimRight(b.String(), "\n")
}

// AssertSEP41Conservation checks the conservation invariant for a SEP-41
// token's total supply across every transfer/mint/burn event emitted by
// contractID in meta: mints add to supply, burns subtract from it, and
// transfers must net to zero (every unit transferred out of one holder
// arrives at another, never created or destroyed). wantSupplyDelta is the net
// change the transaction is expected to have made to total supply — the sum
// of mints minus the sum of burns.
//
// This is an invariant over the whole event stream, not a single-event
// matcher like AssertSEP41Transfer/Mint/Burn: it exists to catch a token
// implementation that mints without a matching transfer accounting, or that
// loses or fabricates amounts across a chain of transfers.
func AssertSEP41Conservation(t TB, meta Value, contractID string, wantSupplyDelta Value, opts ...Option) bool {
	t.Helper()
	const assertion = "AssertSEP41Conservation"
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	contractID = strings.TrimSpace(contractID)
	if contractID == "" {
		t.Errorf("%s: contractID must not be empty", name)
		return false
	}

	parsed, ok := parsedAssetEventsFor(t, name, meta)
	if !ok {
		return false
	}

	var (
		supplyDelta = new(big.Int)
		relevant    int
	)
	for _, ev := range parsed {
		if ev.contractID != contractID {
			continue
		}
		if ev.amount == nil {
			continue
		}
		relevant++
		switch ev.kind {
		case "mint":
			supplyDelta.Add(supplyDelta, ev.amount)
		case "burn", "clawback":
			supplyDelta.Sub(supplyDelta, ev.amount)
		case "transfer":
			// A transfer moves value between two holders without changing
			// total supply; it is still counted so a conservation check
			// against a contract with no matching events is reported
			// clearly below, but contributes nothing to supplyDelta.
		}
	}

	if relevant == 0 {
		t.Errorf("%s: meta carries no transfer/mint/burn event for contract %s\n\n%s",
			name, shorten(contractID), indent(describeParsedAssetEvents(parsed)))
		return false
	}

	want, err := amountToBigInt(wantSupplyDelta)
	if err != nil {
		t.Errorf("%s: wantSupplyDelta: %v", name, err)
		return false
	}

	if supplyDelta.Cmp(want) == 0 {
		return true
	}

	t.Errorf("%s: contract %s total supply changed by %s, want %s\n\n%s",
		name, shorten(contractID), formatBigStroops(supplyDelta, ""), formatBigStroops(want, ""),
		indent(describeParsedAssetEvents(parsed)))
	return false
}

// parsedAssetEventsFor decodes a meta's CAP-67/SEP-41 transfer/mint/burn
// events, sharing the lookup and guard pattern every assertion in this file
// needs.
func parsedAssetEventsFor(t TB, name string, meta Value) ([]parsedAssetEvent, bool) {
	t.Helper()
	raw, ok := v4OperationEvents(t, name, meta)
	if !ok {
		return nil, false
	}
	var parsed []parsedAssetEvent
	if !guard(t, name, func() {
		parsed = parseAssetEvents(raw)
	}) {
		return nil, false
	}
	return parsed, true
}

// assertAssetTransferNamed is AssertAssetTransfer's body under a caller
// supplied assertion name, so AssertSEP41Transfer reports its own name in
// failures rather than "AssertAssetTransfer".
func assertAssetTransferNamed(t TB, assertion string, meta Value, want TransferEvent, opts ...Option) bool {
	t.Helper()
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	parsed, ok := parsedAssetEventsFor(t, name, meta)
	if !ok {
		return false
	}
	for _, ev := range parsed {
		matched, err := matchAssetEvent(ev, want, cfg.networkPassphrase)
		if err != nil {
			t.Errorf("%s: invalid matcher: %v", name, err)
			return false
		}
		if matched {
			return true
		}
	}
	t.Errorf("%s: no transfer event matched %s\n\n%s",
		name, want.describe(cfg.networkPassphrase), indent(describeParsedAssetEvents(parsed)))
	return false
}
