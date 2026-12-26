package focus

import (
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
)

// Claim assertions cover the other half of a claimable balance's life:
// AssertClaimableBalanceCreated and AssertClaimableBalanceID check creation,
// AssertClawbackClaimableBalanceMeta checks removal by clawback, and this
// file checks removal by its intended claimant — the ClaimClaimableBalance
// operation.
//
// Unlike creation, a claim names the balance it acts on: the id is an input
// to the operation, not something only the result records. What the result
// decides is whether the claim succeeded, and what the ledger does (or does
// not) remove.

// AssertClaimClaimableBalance checks that the ClaimClaimableBalance
// operation at index in env claims balanceID on behalf of claimant, and that
// its result matches wantCode.
//
// balanceID accepts the forms AssertClaimableBalanceID documents: an
// xdr.ClaimableBalanceId, a raw 32-byte hash, or a 64-character hex string.
// claimant accepts a strkey address, an xdr.AccountId or an xdr.MuxedAccount
// — it is checked against the operation's source account, falling back to
// the transaction's source account when the operation sets none.
//
// wantCode is the short result code lens produces, such as
// "claim_claimable_balance_success" or "claim_claimable_balance_does_not_exist".
// When wantCode is the success code, meta is also checked: the balance's
// entry must have been removed from the ledger. A failure code does not
// change the ledger, so no such check runs for one; meta may be nil in that
// case.
func AssertClaimClaimableBalance(t TB, env Value, meta Value, result Value, index int, balanceID Value, claimant Value, wantCode string) bool {
	t.Helper()
	const assertion = "AssertClaimClaimableBalance"

	want, ok := resolveWantedBalanceHash(t, assertion, balanceID)
	if !ok {
		return false
	}
	addr, ok := resolveAccount(t, assertion, "claimant", claimant)
	if !ok {
		return false
	}

	wantID := xdr.ClaimableBalanceId{
		Type: xdr.ClaimableBalanceIdTypeClaimableBalanceIdTypeV0,
		V0:   &want,
	}

	envelope, _, ok2 := envelopeFrom(t, assertion, env)
	if !ok2 {
		return false
	}
	_, claimedID, submitter, ok := claimOperationAt(t, assertion, *envelope, index)
	if !ok {
		return false
	}
	if !claimableBalanceIDEqual(claimedID, wantID) {
		t.Errorf("%s: operation %d claims balance %s, want %s",
			assertion, index, describeClaimableBalanceID(claimedID), describeClaimableBalanceID(wantID))
		return false
	}
	if submitter != "" && submitter != addr {
		t.Errorf("%s: operation %d is submitted by %s, want claimant %s",
			assertion, index, shorten(submitter), shorten(addr))
		return false
	}

	op2, s, ok := operationResult(t, assertion, result, index)
	if !ok {
		return false
	}
	if op2.Result == nil {
		t.Errorf("%s: operation %d has no result", assertion, index)
		return false
	}

	got := op2.Result.Code
	if got != wantCode {
		var b strings.Builder
		fmt.Fprintf(&b, "%s: operation %d claim result is %q, want %q\n\n", assertion, index, got, wantCode)
		fmt.Fprintf(&b, "  got:  %s\n", describeReason(*op2.Result))
		if wantReason, ok := lens.ReasonByCode(wantCode); ok {
			fmt.Fprintf(&b, "  want: %s\n", describeReason(wantReason))
		} else {
			fmt.Fprintf(&b, "  want: %q (not a known result code)\n", wantCode)
		}
		b.WriteString(indent(explainOutcome(s)))
		t.Errorf("%s", b.String())
		return false
	}

	if wantCode != "claim_claimable_balance_success" {
		return true
	}

	keyID, err := claimableBalanceKeyID(claimedID)
	if err != nil {
		t.Errorf("%s: encoding claimed balance id: %v", assertion, err)
		return false
	}
	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return false
	}
	_, removed := claimableBalanceChanges(changes, keyID)
	if !removed {
		t.Errorf("%s: claim succeeded, but balance %s was not removed from the ledger\n\n%s",
			assertion, describeClaimableBalanceID(claimedID), indent(describeChanges(changes)))
		return false
	}
	return true
}

// claimOperationAt locates the ClaimClaimableBalance operation at index,
// returning the balance id it names and the address submitting it (empty
// when the operation sets no explicit source, in which case the caller
// falls back to the transaction's own source).
func claimOperationAt(t TB, assertion string, env xdr.TransactionEnvelope, index int) (xdr.ClaimClaimableBalanceOp, xdr.ClaimableBalanceId, string, bool) {
	t.Helper()

	var ops []xdr.Operation
	switch env.Type {
	case xdr.EnvelopeTypeEnvelopeTypeTxV0:
		if env.V0 != nil {
			ops = env.V0.Tx.Operations
		}
	case xdr.EnvelopeTypeEnvelopeTypeTx:
		if env.V1 != nil {
			ops = env.V1.Tx.Operations
		}
	case xdr.EnvelopeTypeEnvelopeTypeTxFeeBump:
		if env.FeeBump != nil && env.FeeBump.Tx.InnerTx.V1 != nil {
			ops = env.FeeBump.Tx.InnerTx.V1.Tx.Operations
		}
	}
	if index < 0 || index >= len(ops) {
		t.Errorf("%s: no operation at index %d; the envelope carries %d operation(s)",
			assertion, index, len(ops))
		return xdr.ClaimClaimableBalanceOp{}, xdr.ClaimableBalanceId{}, "", false
	}
	op := ops[index]
	if op.Body.Type != xdr.OperationTypeClaimClaimableBalance || op.Body.ClaimClaimableBalanceOp == nil {
		t.Errorf("%s: operation %d is type %s, want ClaimClaimableBalance",
			assertion, index, op.Body.Type.String())
		return xdr.ClaimClaimableBalanceOp{}, xdr.ClaimableBalanceId{}, "", false
	}

	var submitter string
	if op.SourceAccount != nil {
		submitter = op.SourceAccount.ToAccountId().Address()
	} else {
		var txSource *xdr.MuxedAccount
		switch env.Type {
		case xdr.EnvelopeTypeEnvelopeTypeTxV0:
			if env.V0 != nil {
				acc := xdr.AccountId{Type: xdr.PublicKeyTypePublicKeyTypeEd25519, Ed25519: &env.V0.Tx.SourceAccountEd25519}
				addr := acc.Address()
				submitter = addr
			}
		case xdr.EnvelopeTypeEnvelopeTypeTx:
			if env.V1 != nil {
				txSource = &env.V1.Tx.SourceAccount
			}
		case xdr.EnvelopeTypeEnvelopeTypeTxFeeBump:
			if env.FeeBump != nil && env.FeeBump.Tx.InnerTx.V1 != nil {
				txSource = &env.FeeBump.Tx.InnerTx.V1.Tx.SourceAccount
			}
		}
		if txSource != nil {
			submitter = txSource.ToAccountId().Address()
		}
	}

	return *op.Body.ClaimClaimableBalanceOp, op.Body.ClaimClaimableBalanceOp.BalanceId, submitter, true
}
