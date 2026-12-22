package focus

// AssertClawbackClaimableBalanceMeta verifies that meta records removal of
// the specified claimable balance as part of a clawback.
//
// meta accepts the transaction meta in any Value form, and wantBalanceID the
// balance id as an xdr.ClaimableBalanceId or in any form the other claimable
// balance assertions accept.
func AssertClawbackClaimableBalanceMeta(t TB, meta Value, wantBalanceID Value, opts ...Option) bool {
	t.Helper()
	const assertion = "AssertClawbackClaimableBalanceMeta"
	name := newConfig(opts...).assertionName(assertion)
	balanceID, err := coerceClaimableBalanceID(wantBalanceID)
	if err != nil {
		t.Errorf("%s: wantBalanceID could not be read: %v", name, err)
		return false
	}
	keyID, err := claimableBalanceKeyID(balanceID)
	if err != nil {
		t.Errorf("%s: encoding the claimable balance key: %v", name, err)
		return false
	}
	changes, ok := ledgerChanges(t, name, meta)
	if !ok {
		return false
	}
	matching, removed := claimableBalanceChanges(changes, keyID)
	if removed {
		return true
	}
	if len(matching) == 0 {
		t.Errorf("%s: the transaction made no ledger change to claimable balance %s\n\n%s",
			name, describeClaimableBalanceID(balanceID), indent(describeChanges(changes)))
		return false
	}
	t.Errorf("%s: claimable balance %s was not revoked; the transaction left it present\n\n%s",
		name, describeClaimableBalanceID(balanceID), indent(describeChanges(matching)))
	return false
}
