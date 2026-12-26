package focus

import (
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// AssertAuthInvocationTree and AssertContractAuthValid (auth.go) check that a
// Soroban authorization entry names the right invoker and covers the right
// call — structure, not cryptography. As auth.go's own package doc says, the
// signature itself is deliberately not checked there, because verifying it
// needs the network passphrase, which those assertions are never handed.
//
// This file is that missing half. AssertSorobanAuthSignaturesValid is handed
// the passphrase and verifies, for every authorization entry that names an
// account address, that its signature really does prove what the structural
// assertions assume: that the named account signed exactly this nonce, this
// expiration ledger and this invocation tree, on this network. A fixture can
// carry an entry that passes every structural check and still fail this one —
// a signature made for a different network, or for a tampered nonce — because
// nothing about the XDR's shape reveals that; only the cryptography does.

// sorobanAuthSignatureHelp is appended to a verification failure, since it is
// easy to mistake "the signature does not verify" for "the entry is
// malformed", which AssertContractAuthValid already checks elsewhere.
const sorobanAuthSignatureHelp = "\n\n  This is a signature failure, not a structural one: the entry's shape " +
	"is fine, but its signature does not prove what it claims to. Check that it was signed for this " +
	"network passphrase, and that the nonce, expiration ledger and invocation tree were not changed " +
	"after signing."

// AssertSorobanAuthSignaturesValid checks that every Soroban authorization
// entry in envelope that names an account address carries a valid Ed25519
// signature over its authorization preimage — the structure CAP-46-11
// defines as HashIdPreimageSorobanAuthorization — bound to
// networkPassphrase.
//
// The signature is expected in the convention the Soroban example and test
// "account" contracts use: Signature is a vector of maps, each with a
// "public_key" entry (32 bytes) and a "signature" entry (64 bytes). An entry
// verifies when at least one element of that vector carries a valid
// signature from the credential's own address. A custom account contract is
// free to interpret its Signature payload differently, in which case this
// assertion reports that the shape was not recognized rather than guessing.
//
// An entry naming a contract address is skipped: a contract has no Ed25519
// key of its own to verify against, and what a custom account contract
// accepts as proof is up to that contract, not something an offline
// assertion can check.
//
// Every entry's SignatureExpirationLedger is checked against ledger, which a
// test passes as the ledger it means to evaluate the transaction at — often
// the ledger a captured simulation ran against. Pass
// WithIgnoreSorobanAuthExpiration to skip that check for a fixture captured
// long enough ago that the expiration having passed is expected rather than
// a bug.
func AssertSorobanAuthSignaturesValid(t TB, envelope Value, networkPassphrase string, ledger uint32, opts ...Option) bool {
	t.Helper()
	const assertion = "AssertSorobanAuthSignaturesValid"
	return SafeExec(t, assertion, func() bool {
		cfg := newConfig(opts...)

		env, _, ok := envelopeFrom(t, assertion, envelope)
		if !ok {
			return false
		}

		var findings []sorobanAuthSigFinding
		var networkID [32]byte
		if !guard(t, assertion, func() {
			networkID = network.ID(networkPassphrase)
			findings = checkSorobanAuthSignatures(env, networkID, ledger, cfg.skipSorobanAuthExpiration)
		}) {
			return false
		}

		if len(findings) == 0 {
			t.Errorf("%s: the transaction carries no Soroban authorization entry naming an account address, "+
				"so there was nothing to verify a signature against", assertion)
			return false
		}

		pass := true
		for _, f := range findings {
			if f.err != "" {
				pass = false
				t.Errorf("%s: entry %d (invoker %s): %s%s", assertion, f.index, f.invoker, f.err, sorobanAuthSignatureHelp)
			}
		}
		return pass
	})
}

// sorobanAuthSigFinding is the outcome of checking one authorization entry.
type sorobanAuthSigFinding struct {
	index   int
	invoker string
	// err is empty when the entry's signature verified.
	err string
}

// checkSorobanAuthSignatures walks every invoke_host_function operation's
// authorization entries and verifies the ones that name an account address.
// It calls generated accessors, so it must run behind guard.
func checkSorobanAuthSignatures(
	env *xdr.TransactionEnvelope, networkID [32]byte, ledger uint32, skipExpiration bool,
) []sorobanAuthSigFinding {
	var findings []sorobanAuthSigFinding
	index := 0
	for _, op := range env.Operations() {
		if op.Body.Type != xdr.OperationTypeInvokeHostFunction {
			continue
		}
		invoke := op.Body.InvokeHostFunctionOp
		if invoke == nil {
			continue
		}
		for _, entry := range invoke.Auth {
			creds, ok := addressCredentials(entry.Credentials)
			if !ok {
				continue
			}
			finding := sorobanAuthSigFinding{index: index, invoker: describeCredentialAddress(creds.Address)}
			finding.err = verifySorobanAuthEntry(creds, entry.RootInvocation, networkID, ledger, skipExpiration)
			findings = append(findings, finding)
			index++
		}
	}
	return findings
}

// addressCredentials extracts the SorobanAddressCredentials from whichever
// address-naming arm of the union is set, treating ADDRESS and ADDRESS_V2
// alike: both carry the same credential shape, and only their delegation
// semantics differ, which this assertion does not need.
func addressCredentials(creds xdr.SorobanCredentials) (xdr.SorobanAddressCredentials, bool) {
	switch creds.Type {
	case xdr.SorobanCredentialsTypeSorobanCredentialsAddress:
		if creds.Address == nil {
			return xdr.SorobanAddressCredentials{}, false
		}
		return *creds.Address, true
	case xdr.SorobanCredentialsTypeSorobanCredentialsAddressV2:
		if creds.AddressV2 == nil {
			return xdr.SorobanAddressCredentials{}, false
		}
		return *creds.AddressV2, true
	default:
		return xdr.SorobanAddressCredentials{}, false
	}
}

// describeCredentialAddress renders the credential's address for a failure
// message, falling back to naming the problem when it cannot be read.
func describeCredentialAddress(address xdr.ScAddress) string {
	s, err := address.String()
	if err != nil {
		return "(address could not be read)"
	}
	return shorten(s)
}

// verifySorobanAuthEntry checks one address-credentialed entry's expiration
// and signature. It returns an empty string when the entry verifies.
func verifySorobanAuthEntry(
	creds xdr.SorobanAddressCredentials, invocation xdr.SorobanAuthorizedInvocation,
	networkID [32]byte, ledger uint32, skipExpiration bool,
) string {
	if creds.Address.Type != xdr.ScAddressTypeScAddressTypeAccount {
		return "" // a contract address has no Ed25519 key to verify; treated as not applicable.
	}
	accountID, ok := creds.Address.GetAccountId()
	if !ok {
		return "the credentials claim an account address but carry none"
	}
	pubKey, ok := accountID.GetEd25519()
	if !ok {
		return "the account address is not an Ed25519 public key (it is a muxed or unsupported form)"
	}

	if !skipExpiration && ledger != 0 && ledger > uint32(creds.SignatureExpirationLedger) {
		return fmt.Sprintf("the signature expired at ledger %d, which is before ledger %d",
			creds.SignatureExpirationLedger, ledger)
	}

	preimage := xdr.HashIdPreimage{
		Type: xdr.EnvelopeTypeEnvelopeTypeSorobanAuthorization,
		SorobanAuthorization: &xdr.HashIdPreimageSorobanAuthorization{
			NetworkId:                 xdr.Hash(networkID),
			Nonce:                     creds.Nonce,
			SignatureExpirationLedger: creds.SignatureExpirationLedger,
			Invocation:                invocation,
		},
	}
	raw, err := preimage.MarshalBinary()
	if err != nil {
		return fmt.Sprintf("building the authorization preimage: %v", err)
	}
	payloadHash := sha256.Sum256(raw)

	sigs, ok := decodeAccountSignatures(creds.Signature)
	if !ok {
		return "the Signature value is not in the vector-of-{public_key,signature}-maps shape this " +
			"assertion knows how to verify; a custom account contract's own signature scheme cannot " +
			"be checked offline"
	}
	if len(sigs) == 0 {
		return "the Signature value carries no signature entries"
	}

	for _, s := range sigs {
		if len(s.publicKey) != ed25519.PublicKeySize || len(s.signature) != ed25519.SignatureSize {
			continue
		}
		if string(s.publicKey) != string(pubKey[:]) {
			continue
		}
		if ed25519.Verify(s.publicKey, payloadHash[:], s.signature) {
			return ""
		}
		return "a signature from the credential's own address was found, but it does not verify " +
			"against the authorization preimage"
	}
	return "no signature entry in the Signature value was made by the credential's own address"
}

// accountSignature is one decoded {public_key, signature} pair.
type accountSignature struct {
	publicKey []byte
	signature []byte
}

// decodeAccountSignatures reads sig as a vector of maps, each with a
// "public_key" bytes entry and a "signature" bytes entry — the convention
// the Soroban example and test "account" contracts use. ok is false when sig
// is not a vector, or none of its elements are maps of that shape.
func decodeAccountSignatures(sig xdr.ScVal) (out []accountSignature, ok bool) {
	if sig.Type != xdr.ScValTypeScvVec || sig.Vec == nil || *sig.Vec == nil {
		return nil, false
	}
	for _, elem := range **sig.Vec {
		s, found := decodeOneAccountSignature(elem)
		if !found {
			continue
		}
		out = append(out, s)
		ok = true
	}
	return out, ok
}

// decodeOneAccountSignature reads one vector element as a
// {public_key, signature} map.
func decodeOneAccountSignature(elem xdr.ScVal) (accountSignature, bool) {
	if elem.Type != xdr.ScValTypeScvMap || elem.Map == nil || *elem.Map == nil {
		return accountSignature{}, false
	}
	var s accountSignature
	for _, entry := range **elem.Map {
		key := scMapKeyName(entry.Key)
		switch key {
		case "public_key":
			if entry.Val.Type == xdr.ScValTypeScvBytes && entry.Val.Bytes != nil {
				s.publicKey = []byte(*entry.Val.Bytes)
			}
		case "signature":
			if entry.Val.Type == xdr.ScValTypeScvBytes && entry.Val.Bytes != nil {
				s.signature = []byte(*entry.Val.Bytes)
			}
		}
	}
	if s.publicKey == nil || s.signature == nil {
		return accountSignature{}, false
	}
	return s, true
}

// scMapKeyName reads a map key as a plain string, from either a symbol or a
// string ScVal — the two forms a map key can take.
func scMapKeyName(key xdr.ScVal) string {
	switch key.Type {
	case xdr.ScValTypeScvSymbol:
		if key.Sym != nil {
			return string(*key.Sym)
		}
	case xdr.ScValTypeScvString:
		if key.Str != nil {
			return string(*key.Str)
		}
	}
	return ""
}
