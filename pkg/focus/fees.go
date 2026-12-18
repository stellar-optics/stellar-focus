package focus

import (
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// Fee assertions read the fees a transaction was actually charged rather than
// the fee bid a test declares. On Soroban the two are far apart — the bid
// includes a refundable resource budget, the charge is what execution used —
// so a test that cares about cost is usually asserting on the result and the
// meta, not on the envelope.

// AssertConsumedFeeWithin checks that the fee a transaction was charged does
// not exceed limit, in stroops.
//
// Unlike AssertFee, which checks the fee bid on an envelope, this reads
// FeeCharged from the result: the inclusion fee plus the non-refundable and
// refundable resource fees the source account actually paid. It is the
// assertion to reach for when the point of the test is a fee ceiling.
func AssertConsumedFeeWithin(t TB, result Value, limit int64) bool {
	t.Helper()

	s, ok := summarize(t, "AssertConsumedFeeWithin", result, "TransactionResult")
	if !ok {
		return false
	}
	if s.FeeCharged <= limit {
		return true
	}

	t.Errorf("AssertConsumedFeeWithin: fee charged is %s, want at most %s (over by %s)",
		stroops(s.FeeCharged), stroops(limit), stroops(s.FeeCharged-limit))
	return false
}

// AssertRefundFeeEqual checks the refundable resource fee charged for a
// Soroban transaction, in stroops, as recorded in its transaction meta.
//
// Refundable fees cover what is charged against actual usage — rent, events
// and the return value — while non-refundable fees cover the resources the
// transaction declared. A failed transaction never consumes the refundable
// part, so this doubles as an assertion that a transaction did not get far
// enough to spend it.
func AssertRefundFeeEqual(t TB, meta Value, want int64) bool {
	t.Helper()

	fees, ok := sorobanResourceFees(t, "AssertRefundFeeEqual", meta)
	if !ok {
		return false
	}
	if got := int64(fees.TotalRefundableResourceFeeCharged); got != want {
		t.Errorf("AssertRefundFeeEqual: refundable resource fee is %s, want %s\n\n%s",
			stroops(got), stroops(want), indent(describeResourceFees(fees)))
		return false
	}
	return true
}

// sorobanResourceFees extracts the resource fee breakdown from a transaction
// meta, reporting why when the meta does not carry one.
func sorobanResourceFees(t TB, assertion string, meta Value) (xdr.SorobanTransactionMetaExtV1, bool) {
	var fees xdr.SorobanTransactionMetaExtV1

	soroban, ok := sorobanMeta(t, assertion, meta)
	if !ok {
		return fees, false
	}

	var has bool
	if !guard(t, assertion, func() { fees, has = soroban.Ext.GetV1() }) {
		return fees, false
	}
	if !has {
		t.Errorf("%s: this Soroban meta carries no resource fee breakdown "+
			"(its extension is empty), so the refundable fee was not recorded", assertion)
		return fees, false
	}
	return fees, true
}

// describeResourceFees renders the whole fee breakdown, because refundable and
// non-refundable fees move for different reasons and a mismatch is far easier
// to read with both on screen.
func describeResourceFees(fees xdr.SorobanTransactionMetaExtV1) string {
	var b strings.Builder
	fmt.Fprintf(&b, "non-refundable resource fee: %s\n",
		stroops(int64(fees.TotalNonRefundableResourceFeeCharged)))
	fmt.Fprintf(&b, "refundable resource fee:     %s\n",
		stroops(int64(fees.TotalRefundableResourceFeeCharged)))
	fmt.Fprintf(&b, "  of which rent:             %s",
		stroops(int64(fees.RentFeeCharged)))
	return b.String()
}

// FeeEventStage constants expose the Protocol 23 (CAP-67) transaction event
// stages where fee charges and refunds are emitted.
const (
	// FeeStageBeforeAllTxs marks the fee charged before transaction execution.
	FeeStageBeforeAllTxs xdr.TransactionEventStage = xdr.TransactionEventStageTransactionEventStageBeforeAllTxs
	// FeeStageAfterTx marks a per-transaction fee adjustment (such as a Soroban
	// refundable resource fee refund) emitted immediately after the transaction.
	FeeStageAfterTx xdr.TransactionEventStage = xdr.TransactionEventStageTransactionEventStageAfterTx
	// FeeStageAfterAllTxs marks a fee adjustment emitted after all transactions
	// in the ledger have been applied.
	FeeStageAfterAllTxs xdr.TransactionEventStage = xdr.TransactionEventStageTransactionEventStageAfterAllTxs
)

// FeeEvent describes a CAP-67 transaction-level "fee" event stored in
// TransactionMetaV4.Events.
//
// Positive amounts represent fee charges; negative amounts represent refunds.
// An empty Account acts as a wildcard when matching.
type FeeEvent struct {
	Stage   xdr.TransactionEventStage
	Account string
	Amount  int64
}

// AssertFeeEvents checks that the CAP-67 transaction-level fee events in a
// Protocol 23 (TransactionMetaV4) meta match want in exact count and order,
// including their stage, account, and stroop amount.
func AssertFeeEvents(t TB, meta Value, want ...FeeEvent) bool {
	t.Helper()
	const assertion = "AssertFeeEvents"

	events, ok := transactionFeeEvents(t, assertion, meta)
	if !ok {
		return false
	}

	if len(events) != len(want) {
		t.Errorf("%s: meta has %d fee event(s), want %d\n\n%s",
			assertion, len(events), len(want), indent(describeFeeEvents(events)))
		return false
	}

	for i, w := range want {
		got := events[i]
		if got.Stage != w.Stage {
			t.Errorf("%s: fee event %d of %d has stage %s, want %s\n\n%s",
				assertion, i, len(want), feeStageName(got.Stage), feeStageName(w.Stage),
				indent(describeFeeEvents(events)))
			return false
		}
		if strings.TrimSpace(w.Account) != "" {
			wantAddr, err := addressFromString(w.Account)
			if err != nil {
				t.Errorf("%s: want[%d].Account could not be read: %v", assertion, i, err)
				return false
			}
			if got.Account != wantAddr {
				t.Errorf("%s: fee event %d of %d has account %s, want %s\n\n%s",
					assertion, i, len(want), shorten(got.Account), shorten(wantAddr),
					indent(describeFeeEvents(events)))
				return false
			}
		}
		if got.Amount != w.Amount {
			t.Errorf("%s: fee event %d of %d has amount %s, want %s\n\n%s",
				assertion, i, len(want), formatFeeStroops(got.Amount), formatFeeStroops(w.Amount),
				indent(describeFeeEvents(events)))
			return false
		}
	}
	return true
}

// AssertNetFeeCharged sums the Protocol 23 (CAP-67) transaction-level fee
// events (positive charges plus negative refunds) in TransactionMetaV4.Events
// and checks that the net fee equals wantStroops.
func AssertNetFeeCharged(t TB, meta Value, wantStroops int64) bool {
	t.Helper()
	const assertion = "AssertNetFeeCharged"

	events, ok := transactionFeeEvents(t, assertion, meta)
	if !ok {
		return false
	}

	var net int64
	for _, ev := range events {
		net += ev.Amount
	}
	if net == wantStroops {
		return true
	}

	t.Errorf("%s: net fee charged from fee events is %s, want %s\n\n%s",
		assertion, formatFeeStroops(net), formatFeeStroops(wantStroops),
		indent(describeFeeEvents(events)))
	return false
}

// transactionFeeEvents extracts CAP-67 "fee" events from TransactionMetaV4.Events,
// failing clearly on pre-V4 metas.
func transactionFeeEvents(t TB, assertion string, meta Value) ([]FeeEvent, bool) {
	t.Helper()

	decoded, ok := resolve(t, assertion, "", meta, "TransactionMeta")
	if !ok {
		return nil, false
	}
	m, ok := decoded.Raw.(*xdr.TransactionMeta)
	if !ok {
		t.Errorf("%s: value is a %s, want a TransactionMeta", assertion, decoded.Type)
		return nil, false
	}

	var (
		version  int32
		events   []FeeEvent
		parseErr error
	)
	if !guard(t, assertion, func() {
		version = m.V
		if m.V != 4 || m.V4 == nil {
			return
		}
		for _, tev := range m.V4.Events {
			ev := tev.Event
			if ev.Type != xdr.ContractEventTypeContract || ev.Body.V != 0 || ev.Body.V0 == nil {
				continue
			}
			topics := ev.Body.V0.Topics
			if len(topics) < 2 {
				continue
			}
			sym, isSym := topics[0].GetSym()
			if !isSym || string(sym) != "fee" {
				continue
			}
			addr, err := scAddressString(topics[1])
			if err != nil {
				parseErr = fmt.Errorf("invalid fee event account topic: %w", err)
				return
			}
			parts, isI128 := ev.Body.V0.Data.GetI128()
			if !isI128 {
				parseErr = fmt.Errorf("invalid fee event amount type %s, want i128", ev.Body.V0.Data.Type)
				return
			}
			bigAmt := i128ToBigInt(parts)
			if !bigAmt.IsInt64() {
				parseErr = fmt.Errorf("fee event amount %s overflows int64", bigAmt.String())
				return
			}
			events = append(events, FeeEvent{
				Stage:   tev.Stage,
				Account: addr,
				Amount:  bigAmt.Int64(),
			})
		}
	}) {
		return nil, false
	}
	if version != 4 {
		t.Errorf("%s: meta is TransactionMetaV%d; transaction-level fee events start at "+
			"Protocol 23 (TransactionMetaV4)", assertion, version)
		return nil, false
	}
	if parseErr != nil {
		t.Errorf("%s: %v", assertion, parseErr)
		return nil, false
	}
	return events, true
}

func feeStageName(stage xdr.TransactionEventStage) string {
	switch stage {
	case FeeStageBeforeAllTxs:
		return "before_all_txs"
	case FeeStageAfterTx:
		return "after_tx"
	case FeeStageAfterAllTxs:
		return "after_all_txs"
	default:
		return fmt.Sprintf("stage(%d)", int32(stage))
	}
}

func formatFeeStroops(v int64) string {
	neg := v < 0
	abs := v
	if neg {
		abs = -abs
	}
	whole := abs / 10_000_000
	frac := abs % 10_000_000
	sign := ""
	if neg {
		sign = "-"
	}
	return fmt.Sprintf("%d (%s%d.%07d XLM)", v, sign, whole, frac)
}

func describeFeeEvents(events []FeeEvent) string {
	if len(events) == 0 {
		return "the transaction meta carries no fee events"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "fee events present (%d):\n", len(events))
	for i, ev := range events {
		fmt.Fprintf(&b, "  [%d] stage=%-14s account=%s amount=%s\n",
			i, feeStageName(ev.Stage), shorten(ev.Account), formatFeeStroops(ev.Amount))
	}
	return strings.TrimRight(b.String(), "\n")
}
