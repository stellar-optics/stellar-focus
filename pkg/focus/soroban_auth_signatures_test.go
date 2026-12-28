package focus_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"strings"
	"testing"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
	"github.com/stellar-optics/stellar-focus/pkg/focus/require"
	"github.com/stellar-optics/stellar-focus/pkg/focustest"
)

const sigTestPassphrase = "signature test network passphrase"

// sigTestSigner is an Ed25519 keypair the signature tests control, so a
// fixture can be signed and the assertion can actually verify something
// cryptographic rather than just matching shapes.
type sigTestSigner struct {
	address string
	public  ed25519.PublicKey
	private ed25519.PrivateKey
}

func newSigTestSigner(t *testing.T) sigTestSigner {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}
	address := strkey.MustEncode(strkey.VersionByteAccountID, pub)
	return sigTestSigner{address: address, public: pub, private: priv}
}

// signedAccountSignature builds the Signature ScVal convention this
// assertion verifies against: a vector of one {public_key, signature} map.
func signedAccountSignature(signer sigTestSigner, payloadHash [32]byte) xdr.ScVal {
	sig := ed25519.Sign(signer.private, payloadHash[:])
	pubBytes := xdr.ScBytes(append([]byte(nil), signer.public...))
	sigBytes := xdr.ScBytes(sig)
	entry := xdr.ScVal{
		Type: xdr.ScValTypeScvMap,
		Map: mapPtr([]xdr.ScMapEntry{
			{
				Key: xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: symPtr("public_key")},
				Val: xdr.ScVal{Type: xdr.ScValTypeScvBytes, Bytes: &pubBytes},
			},
			{
				Key: xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: symPtr("signature")},
				Val: xdr.ScVal{Type: xdr.ScValTypeScvBytes, Bytes: &sigBytes},
			},
		}),
	}
	return xdr.ScVal{Type: xdr.ScValTypeScvVec, Vec: vecPtr([]xdr.ScVal{entry})}
}

func symPtr(s string) *xdr.ScSymbol { sym := xdr.ScSymbol(s); return &sym }

// sorobanAuthPreimageHash computes the hash a signature in this convention
// must be made over, mirroring what the assertion itself derives.
func sorobanAuthPreimageHash(
	t *testing.T, passphrase string, nonce int64, expiration uint32, invocation xdr.SorobanAuthorizedInvocation,
) [32]byte {
	t.Helper()
	networkID := network.ID(passphrase)
	preimage := xdr.HashIdPreimage{
		Type: xdr.EnvelopeTypeEnvelopeTypeSorobanAuthorization,
		SorobanAuthorization: &xdr.HashIdPreimageSorobanAuthorization{
			NetworkId:                 xdr.Hash(networkID),
			Nonce:                     xdr.Int64(nonce),
			SignatureExpirationLedger: xdr.Uint32(expiration),
			Invocation:                invocation,
		},
	}
	raw, err := preimage.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary() error = %v", err)
	}
	return sha256.Sum256(raw)
}

// signedAddressAuthEntry builds an authorization entry naming signer as the
// credential's address, signed correctly for passphrase, nonce and
// expiration over invocation.
func signedAddressAuthEntry(
	t *testing.T, signer sigTestSigner, expiration uint32,
	invocation xdr.SorobanAuthorizedInvocation,
) xdr.SorobanAuthorizationEntry {
	t.Helper()
	const nonce = 1
	hash := sorobanAuthPreimageHash(t, sigTestPassphrase, nonce, expiration, invocation)
	return xdr.SorobanAuthorizationEntry{
		Credentials: xdr.SorobanCredentials{
			Type: xdr.SorobanCredentialsTypeSorobanCredentialsAddress,
			Address: &xdr.SorobanAddressCredentials{
				Address:                   mustScAddress(t, signer.address),
				Nonce:                     xdr.Int64(nonce),
				SignatureExpirationLedger: xdr.Uint32(expiration),
				Signature:                 signedAccountSignature(signer, hash),
			},
		},
		RootInvocation: invocation,
	}
}

func TestAssertSorobanAuthSignaturesValidPasses(t *testing.T) {
	t.Parallel()

	signer := newSigTestSigner(t)
	contract := constructorContractID(t, 0x30)
	invocation := authInvocation(t, contract, "transfer")
	entry := signedAddressAuthEntry(t, signer, 5000, invocation)
	envelope := invokeEnvelope(t, authOperation(invokeHostFunction(t, contract, "transfer"),
		[]xdr.SorobanAuthorizationEntry{entry}))

	tb := focustest.New()
	if !focus.AssertSorobanAuthSignaturesValid(tb, envelope, sigTestPassphrase, 1000) {
		t.Fatalf("AssertSorobanAuthSignaturesValid() = false, want true; errors: %v", tb.Errors)
	}

	tb2 := focustest.New()
	require.SorobanAuthSignaturesValid(tb2, envelope, sigTestPassphrase, 1000)
	if tb2.Failed() {
		t.Errorf("require.SorobanAuthSignaturesValid() failed: %v", tb2.Errors)
	}
}

func TestAssertSorobanAuthSignaturesValidFailsOnWrongNetwork(t *testing.T) {
	t.Parallel()

	signer := newSigTestSigner(t)
	contract := constructorContractID(t, 0x31)
	invocation := authInvocation(t, contract, "transfer")
	entry := signedAddressAuthEntry(t, signer, 5000, invocation)
	envelope := invokeEnvelope(t, authOperation(invokeHostFunction(t, contract, "transfer"),
		[]xdr.SorobanAuthorizationEntry{entry}))

	tb := focustest.New()
	if focus.AssertSorobanAuthSignaturesValid(tb, envelope, "a different passphrase", 1000) {
		t.Fatal("AssertSorobanAuthSignaturesValid() = true for a signature made for a different network")
	}
	if !strings.Contains(tb.Output(), "does not verify") {
		t.Errorf("failure does not say the signature did not verify:\n%s", tb.Output())
	}
}

func TestAssertSorobanAuthSignaturesValidFailsOnTamperedNonce(t *testing.T) {
	t.Parallel()

	signer := newSigTestSigner(t)
	contract := constructorContractID(t, 0x32)
	invocation := authInvocation(t, contract, "transfer")
	entry := signedAddressAuthEntry(t, signer, 5000, invocation)
	// Tamper with the nonce after signing, without re-signing: a captured
	// fixture edited by hand would look like this.
	entry.Credentials.Address.Nonce = 2

	envelope := invokeEnvelope(t, authOperation(invokeHostFunction(t, contract, "transfer"),
		[]xdr.SorobanAuthorizationEntry{entry}))

	tb := focustest.New()
	if focus.AssertSorobanAuthSignaturesValid(tb, envelope, sigTestPassphrase, 1000) {
		t.Fatal("AssertSorobanAuthSignaturesValid() = true for a tampered nonce")
	}
}

func TestAssertSorobanAuthSignaturesValidFailsOnExpiredSignature(t *testing.T) {
	t.Parallel()

	signer := newSigTestSigner(t)
	contract := constructorContractID(t, 0x33)
	invocation := authInvocation(t, contract, "transfer")
	entry := signedAddressAuthEntry(t, signer, 100, invocation)
	envelope := invokeEnvelope(t, authOperation(invokeHostFunction(t, contract, "transfer"),
		[]xdr.SorobanAuthorizationEntry{entry}))

	tb := focustest.New()
	if focus.AssertSorobanAuthSignaturesValid(tb, envelope, sigTestPassphrase, 1000) {
		t.Fatal("AssertSorobanAuthSignaturesValid() = true for a signature already past its expiration ledger")
	}
	if !strings.Contains(tb.Output(), "expired") {
		t.Errorf("failure does not mention expiration:\n%s", tb.Output())
	}

	tb2 := focustest.New()
	if !focus.AssertSorobanAuthSignaturesValid(tb2, envelope, sigTestPassphrase, 1000, focus.WithIgnoreSorobanAuthExpiration()) {
		t.Fatalf("AssertSorobanAuthSignaturesValid() with WithIgnoreSorobanAuthExpiration() = false, want true; errors: %v", tb2.Errors)
	}
}

func TestAssertSorobanAuthSignaturesValidFailsOnUnrecognizedShape(t *testing.T) {
	t.Parallel()

	signer := newSigTestSigner(t)
	contract := constructorContractID(t, 0x34)
	invocation := authInvocation(t, contract, "transfer")
	entry := xdr.SorobanAuthorizationEntry{
		Credentials: xdr.SorobanCredentials{
			Type: xdr.SorobanCredentialsTypeSorobanCredentialsAddress,
			Address: &xdr.SorobanAddressCredentials{
				Address:                   mustScAddress(t, signer.address),
				Nonce:                     1,
				SignatureExpirationLedger: 5000,
				Signature:                 authSignature(), // a bare bytes vector, not the map shape.
			},
		},
		RootInvocation: invocation,
	}
	envelope := invokeEnvelope(t, authOperation(invokeHostFunction(t, contract, "transfer"),
		[]xdr.SorobanAuthorizationEntry{entry}))

	tb := focustest.New()
	if focus.AssertSorobanAuthSignaturesValid(tb, envelope, sigTestPassphrase, 1000) {
		t.Fatal("AssertSorobanAuthSignaturesValid() = true for an unrecognized Signature shape")
	}
	if !strings.Contains(tb.Output(), "shape") {
		t.Errorf("failure does not mention the shape problem:\n%s", tb.Output())
	}
}

func TestAssertSorobanAuthSignaturesValidSkipsSourceAccountCredentials(t *testing.T) {
	t.Parallel()

	contract := constructorContractID(t, 0x35)
	entry := sourceAuthEntry(t, contract, "transfer")
	envelope := invokeEnvelope(t, authOperation(invokeHostFunction(t, contract, "transfer"),
		[]xdr.SorobanAuthorizationEntry{entry}))

	tb := focustest.New()
	if focus.AssertSorobanAuthSignaturesValid(tb, envelope, sigTestPassphrase, 1000) {
		t.Fatal("AssertSorobanAuthSignaturesValid() = true with only source-account credentials to check")
	}
	if !strings.Contains(tb.Output(), "no Soroban authorization entry naming an account address") {
		t.Errorf("failure does not explain there was nothing to check:\n%s", tb.Output())
	}
}

func TestAssertSorobanAuthSignaturesValidNeverPanics(t *testing.T) {
	t.Parallel()

	tb := focustest.New()
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("AssertSorobanAuthSignaturesValid panicked: %v", r)
		}
	}()
	focus.AssertSorobanAuthSignaturesValid(tb, "not valid XDR at all", sigTestPassphrase, 1000)
}
