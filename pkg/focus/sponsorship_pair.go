package focus

import (
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// AssertSponsoringPair checks that a transaction's operations correctly
// bracket a BeginSponsoringFutureReserves/EndSponsoringFutureReserves pair:
// the Begin names sponsored as the account whose reserves it will cover, the
// operation that begins the pair is issued by sponsor (its source account,
// falling back to the transaction source when the operation has none), the
// pair is balanced (every Begin has a matching End and vice versa), and the
// pair encloses at least the operations identified by wantEnclosed.
//
// Begin/End pairs may nest — a sponsored operation may itself begin another
// sponsorship — so nesting alone is not a failure; only an unmatched Begin, an
// unmatched End, or a pair whose sponsor/sponsored identities do not match
// wantSponsor/wantSponsored is.
//
// wantEnclosed selects the operations that must fall strictly between the
// first matching Begin and its corresponding End, by index into ops. An empty
// wantEnclosed only checks that the pair exists and is balanced.
//
// txSourceAccount is the transaction's source account, used when an operation
// omits its own source account; pass "" if every operation in ops carries an
// explicit source account.
func AssertSponsoringPair(
	t TB, envelope Value, txSourceAccount string,
	wantSponsor, wantSponsored string, wantEnclosed []int, opts ...Option,
) bool {
	t.Helper()
	const assertion = "AssertSponsoringPair"
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	ops, ok := opsFromValue(t, name, envelope)
	if !ok {
		return false
	}

	sponsor, ok := resolveAccount(t, name, "wantSponsor", wantSponsor)
	if !ok {
		return false
	}
	sponsored, ok := resolveAccount(t, name, "wantSponsored", wantSponsored)
	if !ok {
		return false
	}

	frames, unmatched, err := sponsoringFrames(ops, txSourceAccount)
	if err != nil {
		t.Errorf("%s: %v", name, err)
		return false
	}
	if len(unmatched) > 0 {
		t.Errorf("%s: unbalanced Begin/End sponsoring pair(s): %s\n\n%s",
			name, strings.Join(unmatched, "; "), indent(describeSponsoringOps(ops)))
		return false
	}

	for _, f := range frames {
		if f.sponsor != sponsor || f.sponsored != sponsored {
			continue
		}
		if encloses(f, wantEnclosed) {
			return true
		}
	}

	t.Errorf("%s: no balanced sponsoring pair found with sponsor %s, sponsored %s, enclosing %v\n\n%s",
		name, shorten(sponsor), shorten(sponsored), wantEnclosed, indent(describeSponsoringOps(ops)))
	return false
}

// opsFromValue extracts []xdr.Operation from a Value. It accepts a direct
// []xdr.Operation or any Value that resolves to a TransactionEnvelope.
func opsFromValue(t TB, assertion string, v Value) ([]xdr.Operation, bool) {
	t.Helper()
	if ops, ok := v.([]xdr.Operation); ok {
		return ops, true
	}
	env, _, ok := envelopeFrom(t, assertion, v)
	if !ok {
		return nil, false
	}
	switch env.Type {
	case xdr.EnvelopeTypeEnvelopeTypeTx:
		return env.V1.Tx.Operations, true
	case xdr.EnvelopeTypeEnvelopeTypeTxV0:
		return env.V0.Tx.Operations, true
	case xdr.EnvelopeTypeEnvelopeTypeTxFeeBump:
		return env.FeeBump.Tx.InnerTx.V1.Tx.Operations, true
	default:
		t.Errorf("%s: unsupported envelope type %v", assertion, env.Type)
		return nil, false
	}
}

// sponsoringFrame is one matched Begin/End pair.
type sponsoringFrame struct {
	beginIdx, endIdx int
	sponsor          string
	sponsored        string
}

// encloses reports whether every index in want falls strictly between the
// frame's Begin and End.
func encloses(f sponsoringFrame, want []int) bool {
	for _, idx := range want {
		if idx <= f.beginIdx || idx >= f.endIdx {
			return false
		}
	}
	return true
}

// sponsoringFrames walks ops and matches every BeginSponsoringFutureReserves
// with the nearest unmatched following EndSponsoringFutureReserves issued by
// the same source account, as parentheses would be matched. It reports every
// unmatched Begin or End as a description rather than failing on the first
// one, so a caller sees the whole picture at once.
func sponsoringFrames(ops []xdr.Operation, txSourceAccount string) ([]sponsoringFrame, []string, error) {
	type open struct {
		idx       int
		sponsor   string
		sponsored string
	}
	var stack []open
	var frames []sponsoringFrame
	var unmatched []string

	for i, op := range ops {
		src, err := operationSourceAccount(op, txSourceAccount)
		if err != nil {
			return nil, nil, fmt.Errorf("operation %d: %w", i, err)
		}
		switch op.Body.Type {
		case xdr.OperationTypeBeginSponsoringFutureReserves:
			b := op.Body.BeginSponsoringFutureReservesOp
			if b == nil {
				return nil, nil, fmt.Errorf("operation %d: begin-sponsoring operation has no body", i)
			}
			sponsoredAddr, err := b.SponsoredId.GetAddress()
			if err != nil {
				return nil, nil, fmt.Errorf("operation %d: %w", i, err)
			}
			stack = append(stack, open{idx: i, sponsor: src, sponsored: sponsoredAddr})
		case xdr.OperationTypeEndSponsoringFutureReserves:
			if len(stack) == 0 {
				unmatched = append(unmatched, fmt.Sprintf("operation %d is an End with no open Begin", i))
				continue
			}
			top := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			frames = append(frames, sponsoringFrame{
				beginIdx:  top.idx,
				endIdx:    i,
				sponsor:   top.sponsor,
				sponsored: top.sponsored,
			})
		}
	}
	for _, o := range stack {
		unmatched = append(unmatched, fmt.Sprintf("operation %d is a Begin with no matching End", o.idx))
	}
	return frames, unmatched, nil
}

// operationSourceAccount reads the operation's own source account, falling
// back to the transaction's when the operation does not carry one.
func operationSourceAccount(op xdr.Operation, txSourceAccount string) (string, error) {
	if op.SourceAccount != nil {
		return op.SourceAccount.GetAddress()
	}
	return txSourceAccount, nil
}

// describeSponsoringOps renders the operations relevant to sponsoring pairs,
// for use in failure messages.
func describeSponsoringOps(ops []xdr.Operation) string {
	var b strings.Builder
	fmt.Fprintf(&b, "operations (%d):\n", len(ops))
	for i, op := range ops {
		switch op.Body.Type {
		case xdr.OperationTypeBeginSponsoringFutureReserves:
			sponsored := "?"
			if b2 := op.Body.BeginSponsoringFutureReservesOp; b2 != nil {
				if addr, err := b2.SponsoredId.GetAddress(); err == nil {
					sponsored = shorten(addr)
				}
			}
			fmt.Fprintf(&b, "  [%d] BeginSponsoringFutureReserves sponsored=%s\n", i, sponsored)
		case xdr.OperationTypeEndSponsoringFutureReserves:
			fmt.Fprintf(&b, "  [%d] EndSponsoringFutureReserves\n", i)
		default:
			fmt.Fprintf(&b, "  [%d] %s\n", i, operationTypeName(op.Body.Type))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}
