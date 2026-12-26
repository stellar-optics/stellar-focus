package focus

import (
	"fmt"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// AssertAccountMerge and AssertBumpSequence read the typed result an
// AccountMerge or BumpSequence operation left behind — the balance the merge
// moved, or the result code of a sequence bump — directly from the
// transaction's envelope and result, rather than the operation's generic
// success/failure code. AssertAccountMergeMeta and AssertBumpSequenceMeta are
// their meta-side counterparts, checking the ledger entry the operation
// actually removed or updated.

// AssertAccountMerge checks an AccountMerge operation's destination and the
// balance it moved.
//
// envelope is the transaction envelope the operation came from (the
// destination is read from the operation itself, which the result alone does
// not carry); result is the transaction's result; opIndex is the operation's
// index within the transaction. wantDest is the strkey address the source
// account was merged into. wantSourceBalance is the balance the merge moved,
// in stroops — the result's own accounting of what left the source account,
// not a balance read back from meta.
//
// A failed merge has no balance to check: wantSourceBalance is still compared
// against zero in that case, since AccountMergeResult carries no balance for
// a failure, so a test expecting failure should pass 0.
func AssertAccountMerge(t TB, envelope, result Value, opIndex int, wantDest string, wantSourceBalance int64) bool {
	t.Helper()
	const assertion = "AssertAccountMerge"

	env, _, ok := envelopeFrom(t, assertion, envelope)
	if !ok {
		return false
	}
	ops, err := transactionOperations(env)
	if err != nil {
		t.Errorf("%s: could not read operations from envelope: %v", assertion, err)
		return false
	}
	if opIndex < 0 || opIndex >= len(ops) {
		t.Errorf("%s: no operation at index %d; the envelope carries %d operation(s)",
			assertion, opIndex, len(ops))
		return false
	}
	op := ops[opIndex]
	if op.Body.Type != xdr.OperationTypeAccountMerge {
		t.Errorf("%s: operation %d is %s, want AccountMerge", assertion, opIndex, operationTypeName(op.Body.Type))
		return false
	}
	if op.Body.Destination == nil {
		t.Errorf("%s: operation %d carries no destination", assertion, opIndex)
		return false
	}
	gotDest, ok := muxedAddress(t, assertion, *op.Body.Destination)
	if !ok {
		return false
	}

	opResult, ok := accountMergeResult(t, assertion, result, opIndex)
	if !ok {
		return false
	}

	var gotBalance int64
	if opResult.Code == xdr.AccountMergeResultCodeAccountMergeSuccess && opResult.SourceAccountBalance != nil {
		gotBalance = int64(*opResult.SourceAccountBalance)
	}

	if gotDest == wantDest && gotBalance == wantSourceBalance {
		return true
	}

	var lines []string
	if gotDest != wantDest {
		lines = append(lines, fmt.Sprintf("destination is %s, want %s", shorten(gotDest), shorten(wantDest)))
	}
	if gotBalance != wantSourceBalance {
		lines = append(lines, fmt.Sprintf("source balance moved is %d, want %d", gotBalance, wantSourceBalance))
	}
	t.Errorf("%s: operation %d (code %s) — %s", assertion, opIndex, accountMergeCodeName(opResult.Code), joinLines(lines))
	return false
}

// AssertAccountMergeFailed checks that an AccountMerge operation failed with
// the given result code, such as "account_merge_has_sub_entries".
func AssertAccountMergeFailed(t TB, result Value, opIndex int, want string) bool {
	t.Helper()
	return AssertOperationFailed(t, result, opIndex, want)
}

// accountMergeResult locates and type-asserts the AccountMerge result at
// opIndex.
func accountMergeResult(t TB, assertion string, result Value, opIndex int) (xdr.AccountMergeResult, bool) {
	t.Helper()

	results, ok := operationResultsFrom(t, assertion, result)
	if !ok {
		return xdr.AccountMergeResult{}, false
	}
	if opIndex < 0 || opIndex >= len(results) {
		t.Errorf("%s: no operation result at index %d; the result covers %d operation(s)",
			assertion, opIndex, len(results))
		return xdr.AccountMergeResult{}, false
	}
	opResult := results[opIndex]
	if opResult.Tr == nil || opResult.Tr.Type != xdr.OperationTypeAccountMerge || opResult.Tr.AccountMergeResult == nil {
		t.Errorf("%s: operation %d's result is not an AccountMerge result", assertion, opIndex)
		return xdr.AccountMergeResult{}, false
	}
	return *opResult.Tr.AccountMergeResult, true
}

// accountMergeCodeName names an AccountMergeResultCode the short way result
// codes elsewhere in this package are named.
func accountMergeCodeName(code xdr.AccountMergeResultCode) string {
	switch code {
	case xdr.AccountMergeResultCodeAccountMergeSuccess:
		return "account_merge_success"
	case xdr.AccountMergeResultCodeAccountMergeMalformed:
		return "account_merge_malformed"
	case xdr.AccountMergeResultCodeAccountMergeNoAccount:
		return "account_merge_no_account"
	case xdr.AccountMergeResultCodeAccountMergeImmutableSet:
		return "account_merge_immutable_set"
	case xdr.AccountMergeResultCodeAccountMergeHasSubEntries:
		return "account_merge_has_sub_entries"
	case xdr.AccountMergeResultCodeAccountMergeSeqnumTooFar:
		return "account_merge_seqnum_too_far"
	case xdr.AccountMergeResultCodeAccountMergeDestFull:
		return "account_merge_dest_full"
	case xdr.AccountMergeResultCodeAccountMergeIsSponsor:
		return "account_merge_is_sponsor"
	default:
		return fmt.Sprintf("account merge code %d", int32(code))
	}
}

// AssertAccountMergeMeta checks that a transaction meta removed the source
// account's ledger entry, which is what a successful AccountMerge leaves
// behind: the source account entry is gone, never merely updated.
//
// account accepts a strkey address, an xdr.AccountId or an xdr.MuxedAccount.
func AssertAccountMergeMeta(t TB, meta, account Value) bool {
	t.Helper()
	const assertion = "AssertAccountMergeMeta"

	changes, ok := ledgerChanges(t, assertion, meta)
	if !ok {
		return false
	}
	addr, ok := resolveAccount(t, assertion, "account", account)
	if !ok {
		return false
	}

	var (
		removed  bool
		lastKind xdr.LedgerEntryChangeType
		seen     bool
	)
	if !guard(t, assertion, func() {
		for _, c := range changes {
			if c.entryType != xdr.LedgerEntryTypeAccount || c.account != addr {
				continue
			}
			seen = true
			lastKind = c.kind
			removed = c.kind == xdr.LedgerEntryChangeTypeLedgerEntryRemoved
		}
	}) {
		return false
	}

	if removed {
		return true
	}
	if !seen {
		t.Errorf("%s: this meta carries no account entry change for %s, so there is nothing to confirm was removed",
			assertion, shorten(addr))
		return false
	}
	t.Errorf("%s: account %s's last entry change was %s, want it removed (merged away)",
		assertion, shorten(addr), lastKind)
	return false
}

// AssertBumpSequence checks a BumpSequence operation's requested sequence
// number and result code.
//
// envelope is the transaction envelope the operation came from; result is
// the transaction's result; opIndex is the operation's index. wantBumpTo is
// the sequence number the operation asked to bump to (BumpSequenceOp.BumpTo),
// which is compared regardless of whether the bump succeeded — a failed bump
// still names the sequence number it asked for. wantCode is the expected
// result code, such as "bump_sequence_success" or "bump_sequence_bad_seq";
// an empty wantCode skips the result-code check.
func AssertBumpSequence(t TB, envelope, result Value, opIndex int, wantBumpTo int64, wantCode string) bool {
	t.Helper()
	const assertion = "AssertBumpSequence"

	env, _, ok := envelopeFrom(t, assertion, envelope)
	if !ok {
		return false
	}
	ops, err := transactionOperations(env)
	if err != nil {
		t.Errorf("%s: could not read operations from envelope: %v", assertion, err)
		return false
	}
	if opIndex < 0 || opIndex >= len(ops) {
		t.Errorf("%s: no operation at index %d; the envelope carries %d operation(s)",
			assertion, opIndex, len(ops))
		return false
	}
	op := ops[opIndex]
	if op.Body.Type != xdr.OperationTypeBumpSequence || op.Body.BumpSequenceOp == nil {
		t.Errorf("%s: operation %d is %s, want BumpSequence", assertion, opIndex, operationTypeName(op.Body.Type))
		return false
	}
	gotBumpTo := int64(op.Body.BumpSequenceOp.BumpTo)

	if gotBumpTo != wantBumpTo {
		t.Errorf("%s: operation %d asks to bump to %d, want %d", assertion, opIndex, gotBumpTo, wantBumpTo)
		return false
	}
	if wantCode == "" {
		return true
	}
	return AssertOperationFailedOrSucceeded(t, result, opIndex, wantCode)
}

// AssertOperationFailedOrSucceeded checks an operation's result code whether
// it denotes success or failure, unlike AssertOperationFailed, which refuses
// a success code.
func AssertOperationFailedOrSucceeded(t TB, result Value, opIndex int, wantCode string) bool {
	t.Helper()
	const assertion = "AssertOperationFailedOrSucceeded"

	op, _, ok := operationResult(t, assertion, result, opIndex)
	if !ok {
		return false
	}
	if op.Result == nil {
		t.Errorf("%s: operation %d has no result", assertion, opIndex)
		return false
	}
	if op.Result.Code == wantCode {
		return true
	}
	t.Errorf("%s: operation %d%s result code is %q, want %q\n\n  %s",
		assertion, opIndex, opLabel(op.Type), op.Result.Code, wantCode, describeReason(*op.Result))
	return false
}

// AssertBumpSequenceMeta checks that a transaction meta updated account's
// ledger entry to the given sequence number.
//
// account accepts a strkey address, an xdr.AccountId or an xdr.MuxedAccount.
func AssertBumpSequenceMeta(t TB, meta, account Value, wantSeq int64) bool {
	t.Helper()
	const assertion = "AssertBumpSequenceMeta"

	entry, addr, ok := accountEntryFrom(t, assertion, meta, account, "sequence number")
	if !ok {
		return false
	}

	var got int64
	if !guard(t, assertion, func() { got = int64(entry.Data.Account.SeqNum) }) {
		return false
	}
	if got == wantSeq {
		return true
	}
	t.Errorf("%s: account %s sequence number is %d, want %d", assertion, shorten(addr), got, wantSeq)
	return false
}

// operationResultsFrom decodes result and returns its per-operation results,
// reading through a fee-bump's inner result when present.
func operationResultsFrom(t TB, assertion string, result Value) ([]xdr.OperationResult, bool) {
	t.Helper()

	decoded, ok := resolve(t, assertion, "result", result, "TransactionResult")
	if !ok {
		return nil, false
	}
	txResult, ok := decoded.Raw.(*xdr.TransactionResult)
	if !ok {
		t.Errorf("%s: value is a %s, want a TransactionResult", assertion, decoded.Type)
		return nil, false
	}

	var (
		code    xdr.TransactionResultCode
		results *[]xdr.OperationResult
	)
	if txResult.Result.InnerResultPair != nil {
		inner := txResult.Result.InnerResultPair.Result.Result
		code, results = inner.Code, inner.Results
	} else {
		code, results = txResult.Result.Code, txResult.Result.Results
	}
	if results == nil {
		t.Errorf("%s: transaction result (code %s) carries no per-operation results", assertion, code)
		return nil, false
	}
	return *results, true
}

// joinLines joins failure lines the way other multi-field assertions in this
// package do.
func joinLines(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	out := lines[0]
	for _, l := range lines[1:] {
		out += "; " + l
	}
	return out
}
