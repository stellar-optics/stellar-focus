package focus

import (
	"crypto/ed25519"
	"fmt"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// SEP10ChallengeOptions configures SEP-10 challenge transaction validation.
type SEP10ChallengeOptions struct {
	ServerAccountID        string
	ClientAccountID        string
	HomeDomain             string
	WebAuthDomain          string
	NetworkPassphrase      string
	Now                    time.Time
	RequireClientSignature bool
}

// AssertSEP10Challenge validates a SEP-10 challenge transaction envelope
// against the SEP-10 specification, reporting actionable failures with SEP
// clause references.
func AssertSEP10Challenge(t TB, env xdr.TransactionEnvelope, opts SEP10ChallengeOptions) bool {
	if t != nil {
		t.Helper()
	}

	if opts.ServerAccountID == "" || opts.ClientAccountID == "" || opts.HomeDomain == "" || opts.NetworkPassphrase == "" {
		return failMsg(t, "SEP-10: ServerAccountID, ClientAccountID, HomeDomain, and NetworkPassphrase are required")
	}

	var txSource xdr.MuxedAccount
	var seqNum xdr.SequenceNumber
	var timeBounds *xdr.TimeBounds
	var ops []xdr.Operation
	var sigs []xdr.DecoratedSignature

	switch env.Type {
	case xdr.EnvelopeTypeEnvelopeTypeTxV0:
		v0 := env.MustV0()
		txSource = xdr.MuxedAccount{
			Type:    xdr.CryptoKeyTypeKeyTypeEd25519,
			Ed25519: &v0.Tx.SourceAccountEd25519,
		}
		seqNum = v0.Tx.SeqNum
		timeBounds = v0.Tx.TimeBounds
		ops = v0.Tx.Operations
		sigs = v0.Signatures
	case xdr.EnvelopeTypeEnvelopeTypeTx:
		v1 := env.MustV1()
		txSource = v1.Tx.SourceAccount
		seqNum = v1.Tx.SeqNum
		timeBounds = v1.Tx.Cond.TimeBounds
		ops = v1.Tx.Operations
		sigs = v1.Signatures
	default:
		return failMsg(t, fmt.Sprintf("SEP-10 §2.1: expected TransactionV0 or TransactionV1 envelope, got %v", env.Type))
	}

	if seqNum != 0 {
		return failMsg(t, fmt.Sprintf("SEP-10 §2.1: challenge transaction sequence number must be 0, got %d", seqNum))
	}

	if txSource.Address() != opts.ServerAccountID {
		return failMsg(t, fmt.Sprintf("SEP-10 §2.1: transaction source account %q does not match server %q", txSource.Address(), opts.ServerAccountID))
	}

	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	if timeBounds == nil || timeBounds.MaxTime == 0 {
		return failMsg(t, "SEP-10 §2.1: challenge transaction must have non-zero timeBounds")
	}
	nowUnix := xdr.TimePoint(now.Unix())
	if nowUnix < timeBounds.MinTime || nowUnix > timeBounds.MaxTime {
		return failMsg(t, fmt.Sprintf("SEP-10 §2.1: challenge transaction expired or not yet valid (now=%d, bounds=[%d,%d])", nowUnix, timeBounds.MinTime, timeBounds.MaxTime))
	}

	if len(ops) == 0 {
		return failMsg(t, "SEP-10 §2.1: challenge transaction must contain at least one ManageData operation")
	}

	firstOp := ops[0]
	if firstOp.Body.Type != xdr.OperationTypeManageData {
		return failMsg(t, fmt.Sprintf("SEP-10 §2.1: first operation must be ManageData, got %v", firstOp.Body.Type))
	}
	if firstOp.SourceAccount == nil || firstOp.SourceAccount.Address() != opts.ClientAccountID {
		got := "<nil>"
		if firstOp.SourceAccount != nil {
			got = firstOp.SourceAccount.Address()
		}
		return failMsg(t, fmt.Sprintf("SEP-10 §2.1: first ManageData source account %q does not match client %q", got, opts.ClientAccountID))
	}
	md0 := firstOp.Body.MustManageDataOp()
	wantKey := opts.HomeDomain + " auth"
	if string(md0.DataName) != wantKey {
		return failMsg(t, fmt.Sprintf("SEP-10 §2.1: first ManageData key %q does not match %q", string(md0.DataName), wantKey))
	}
	if md0.DataValue == nil || len(*md0.DataValue) != 64 {
		return failMsg(t, "SEP-10 §2.1: first ManageData value must be a 64-byte nonce")
	}

	foundWebAuthDomain := opts.WebAuthDomain == ""
	for i := 1; i < len(ops); i++ {
		op := ops[i]
		if op.Body.Type != xdr.OperationTypeManageData {
			return failMsg(t, fmt.Sprintf("SEP-10 §2.1: operation[%d] must be ManageData, got %v", i, op.Body.Type))
		}
		if op.SourceAccount == nil || op.SourceAccount.Address() != opts.ServerAccountID {
			return failMsg(t, fmt.Sprintf("SEP-10 §2.1: subsequent ManageData operation[%d] source must be server %q", i, opts.ServerAccountID))
		}
		md := op.Body.MustManageDataOp()
		if string(md.DataName) == "web_auth_domain" && md.DataValue != nil && string(*md.DataValue) == opts.WebAuthDomain {
			foundWebAuthDomain = true
		}
	}
	if !foundWebAuthDomain {
		return failMsg(t, fmt.Sprintf("SEP-10 §2.1: missing web_auth_domain ManageData operation for %q", opts.WebAuthDomain))
	}

	txHash, err := network.HashTransactionInEnvelope(env, opts.NetworkPassphrase)
	if err != nil {
		return failMsg(t, fmt.Sprintf("SEP-10 §2.1: hash transaction: %v", err))
	}

	if !hasValidEd25519Sig(opts.ServerAccountID, txHash[:], sigs) {
		return failMsg(t, fmt.Sprintf("SEP-10 §2.1: missing valid server signature for %q", opts.ServerAccountID))
	}
	if opts.RequireClientSignature && !hasValidEd25519Sig(opts.ClientAccountID, txHash[:], sigs) {
		return failMsg(t, fmt.Sprintf("SEP-10 §3.1: missing valid client signature for %q", opts.ClientAccountID))
	}

	return true
}

func hasValidEd25519Sig(accountID string, hash []byte, sigs []xdr.DecoratedSignature) bool {
	kp, err := keypair.ParseAddress(accountID)
	if err != nil {
		return false
	}
	var rawPub [32]byte
	rawKey := kp.Hint()
	_ = rawKey
	accID, err := xdr.AddressToAccountId(accountID)
	if err != nil {
		return false
	}
	rawPub = accID.MustEd25519()

	for _, sig := range sigs {
		if len(sig.Signature) == ed25519.SignatureSize && ed25519.Verify(ed25519.PublicKey(rawPub[:]), hash, sig.Signature) {
			return true
		}
	}
	return false
}
