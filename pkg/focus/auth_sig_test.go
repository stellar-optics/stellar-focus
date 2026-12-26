package focus_test

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"testing"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/pkg/focus"
)

func buildSignedSorobanAuthEntry(t *testing.T, priv ed25519.PrivateKey, pub ed25519.PublicKey, passphrase string, expLedger uint32) xdr.SorobanAuthorizationEntry {
	t.Helper()

	var pub32 xdr.Uint256
	copy(pub32[:], pub)
	accID := xdr.AccountId{
		Type:    xdr.PublicKeyTypePublicKeyTypeEd25519,
		Ed25519: &pub32,
	}
	inv := xdr.SorobanAuthorizedInvocation{
		Function: xdr.SorobanAuthorizedFunction{
			Type: xdr.SorobanAuthorizedFunctionTypeSorobanAuthorizedFunctionTypeContractFn,
			ContractFn: &xdr.InvokeContractArgs{
				ContractAddress: xdr.ScAddress{
					Type:       xdr.ScAddressTypeScAddressTypeContract,
					ContractId: &xdr.ContractId{},
				},
				FunctionName: "transfer",
			},
		},
	}

	preimage := xdr.HashIdPreimage{
		Type: xdr.EnvelopeTypeEnvelopeTypeSorobanAuthorization,
		SorobanAuthorization: &xdr.HashIdPreimageSorobanAuthorization{
			NetworkId:                 xdr.Hash(network.ID(passphrase)),
			Nonce:                     42,
			SignatureExpirationLedger: xdr.Uint32(expLedger),
			Invocation:                inv,
		},
	}
	raw, err := preimage.MarshalBinary()
	if err != nil {
		t.Fatalf("MarshalBinary() error = %v", err)
	}
	digest := sha256.Sum256(raw)
	sig := ed25519.Sign(priv, digest[:])
	sigBytes := xdr.ScBytes(sig)

	return xdr.SorobanAuthorizationEntry{
		Credentials: xdr.SorobanCredentials{
			Type: xdr.SorobanCredentialsTypeSorobanCredentialsAddress,
			Address: &xdr.SorobanAddressCredentials{
				Address: xdr.ScAddress{
					Type:      xdr.ScAddressTypeScAddressTypeAccount,
					AccountId: &accID,
				},
				Nonce:                     42,
				SignatureExpirationLedger: xdr.Uint32(expLedger),
				Signature: xdr.ScVal{
					Type:  xdr.ScValTypeScvBytes,
					Bytes: &sigBytes,
				},
			},
		},
		RootInvocation: inv,
	}
}

func TestAssertSorobanAuthSignatures(t *testing.T) {
	t.Parallel()

	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("GenerateKey() error = %v", err)
	}

	entry := buildSignedSorobanAuthEntry(t, priv, pub, network.TestNetworkPassphrase, 1000)

	t.Run("valid signature", func(t *testing.T) {
		if !focus.AssertSorobanAuthSignatures(t, []xdr.SorobanAuthorizationEntry{entry}, network.TestNetworkPassphrase, focus.SorobanAuthSignatureOptions{CurrentLedger: 500}) {
			t.Fatal("expected valid signature to pass")
		}
	})

	t.Run("wrong network passphrase", func(t *testing.T) {
		rec := &fakeTB{}
		if focus.AssertSorobanAuthSignatures(rec, []xdr.SorobanAuthorizationEntry{entry}, network.PublicNetworkPassphrase) {
			t.Fatal("expected wrong network passphrase to fail")
		}
		if !rec.failed {
			t.Fatal("expected fakeTB to record failure")
		}
	})

	t.Run("expired signature", func(t *testing.T) {
		rec := &fakeTB{}
		if focus.AssertSorobanAuthSignatures(rec, []xdr.SorobanAuthorizationEntry{entry}, network.TestNetworkPassphrase, focus.SorobanAuthSignatureOptions{CurrentLedger: 1001}) {
			t.Fatal("expected expired signature to fail")
		}
		if !rec.failed {
			t.Fatal("expected fakeTB to record failure")
		}
	})

	t.Run("skip signature check", func(t *testing.T) {
		if !focus.AssertSorobanAuthSignatures(t, []xdr.SorobanAuthorizationEntry{entry}, network.PublicNetworkPassphrase, focus.SorobanAuthSignatureOptions{SkipSignatureCheck: true}) {
			t.Fatal("expected SkipSignatureCheck to pass")
		}
	})
}

type fakeTB struct {
	failed bool
}

func (f *fakeTB) Helper()         {}
func (f *fakeTB) Cleanup(func())  {}
func (f *fakeTB) Name() string    { return "fakeTB" }
func (f *fakeTB) TempDir() string { return "" }
func (f *fakeTB) Errorf(string, ...any) {
	f.failed = true
}
func (f *fakeTB) Fatalf(string, ...any) {
	f.failed = true
}
