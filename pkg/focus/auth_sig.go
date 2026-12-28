package focus

import (
	"crypto/ed25519"
	"crypto/sha256"
	"fmt"

	"github.com/stellar/go-stellar-sdk/network"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// SorobanAuthSignatureOptions configures verification of Soroban authorization
// entry signatures against a network passphrase.
type SorobanAuthSignatureOptions struct {
	// CurrentLedger, when non-zero, requires each address credential's
	// signatureExpirationLedger to be >= CurrentLedger.
	CurrentLedger uint32
	// SkipSignatureCheck skips cryptographic signature verification (useful for
	// volatile captures where signatures were not recorded or are placeholders).
	SkipSignatureCheck bool
}

// AssertSorobanAuthSignatures verifies that every address-based Soroban
// authorization entry in authEntries has a valid Ed25519 signature over the
// HashIDPreimageSorobanAuthorization for networkPassphrase, and has not expired.
// authEntries may be a []xdr.SorobanAuthorizationEntry or any Value that
// resolves to one.
func AssertSorobanAuthSignatures(t TB, authEntries Value, networkPassphrase string, opts ...SorobanAuthSignatureOptions) bool {
	if t != nil {
		t.Helper()
	}

	entries, ok := authEntriesToSlice(authEntries)
	if !ok {
		return failMsg(t, "AssertSorobanAuthSignatures: authEntries must be a []xdr.SorobanAuthorizationEntry")
	}

	var opt SorobanAuthSignatureOptions
	if len(opts) > 0 {
		opt = opts[0]
	}

	if opt.SkipSignatureCheck {
		return true
	}

	if networkPassphrase == "" {
		return failMsg(t, "Soroban auth signature check failed: networkPassphrase must not be empty")
	}

	netID := network.ID(networkPassphrase)

	for i, entry := range entries {
		if entry.Credentials.Type != xdr.SorobanCredentialsTypeSorobanCredentialsAddress {
			continue
		}
		addrCreds := entry.Credentials.MustAddress()

		if opt.CurrentLedger > 0 && uint32(addrCreds.SignatureExpirationLedger) < opt.CurrentLedger {
			return failMsg(t, fmt.Sprintf(
				"Soroban auth entry[%d]: signature expired at ledger %d (current ledger %d)",
				i, addrCreds.SignatureExpirationLedger, opt.CurrentLedger,
			))
		}

		preimage := xdr.HashIdPreimage{
			Type: xdr.EnvelopeTypeEnvelopeTypeSorobanAuthorization,
			SorobanAuthorization: &xdr.HashIdPreimageSorobanAuthorization{
				NetworkId:                 xdr.Hash(netID),
				Nonce:                     addrCreds.Nonce,
				SignatureExpirationLedger: addrCreds.SignatureExpirationLedger,
				Invocation:                entry.RootInvocation,
			},
		}
		raw, err := preimage.MarshalBinary()
		if err != nil {
			return failMsg(t, fmt.Sprintf("Soroban auth entry[%d]: marshal preimage: %v", i, err))
		}
		digest := sha256.Sum256(raw)

		if err := verifySorobanAuthCredsSignature(addrCreds, digest[:]); err != nil {
			return failMsg(t, fmt.Sprintf("Soroban auth entry[%d]: %v", i, err))
		}
	}

	return true
}

func verifySorobanAuthCredsSignature(creds xdr.SorobanAddressCredentials, digest []byte) error {
	switch creds.Signature.Type {
	case xdr.ScValTypeScvBytes:
		sigBytes := creds.Signature.MustBytes()
		if len(sigBytes) != ed25519.SignatureSize {
			return fmt.Errorf("invalid Ed25519 signature length %d, want %d", len(sigBytes), ed25519.SignatureSize)
		}
		if creds.Address.Type != xdr.ScAddressTypeScAddressTypeAccount {
			return fmt.Errorf("raw bytes signature requires an account address, got %v", creds.Address.Type)
		}
		pubKey := creds.Address.MustAccountId().MustEd25519()
		if !ed25519.Verify(ed25519.PublicKey(pubKey[:]), digest, sigBytes) {
			return fmt.Errorf("Ed25519 signature verification failed for account %s", creds.Address.MustAccountId().Address())
		}
		return nil

	case xdr.ScValTypeScvVec:
		vecPtr := creds.Signature.MustVec()
		if vecPtr == nil || len(*vecPtr) == 0 {
			return fmt.Errorf("empty signature vector")
		}
		for idx, item := range *vecPtr {
			if item.Type != xdr.ScValTypeScvMap {
				return fmt.Errorf("signature[%d]: expected ScvMap, got %v", idx, item.Type)
			}
			mPtr := item.MustMap()
			if mPtr == nil {
				return fmt.Errorf("signature[%d]: nil map", idx)
			}
			var pubKey, sig []byte
			for _, kv := range *mPtr {
				if kv.Key.Type != xdr.ScValTypeScvSymbol {
					continue
				}
				switch string(kv.Key.MustSym()) {
				case "public_key":
					if kv.Val.Type == xdr.ScValTypeScvBytes {
						pubKey = kv.Val.MustBytes()
					}
				case "signature":
					if kv.Val.Type == xdr.ScValTypeScvBytes {
						sig = kv.Val.MustBytes()
					}
				}
			}
			if len(pubKey) != ed25519.PublicKeySize || len(sig) != ed25519.SignatureSize {
				return fmt.Errorf("signature[%d]: missing or invalid public_key/signature bytes", idx)
			}
			if !ed25519.Verify(ed25519.PublicKey(pubKey), digest, sig) {
				return fmt.Errorf("signature[%d]: Ed25519 verification failed", idx)
			}
		}
		return nil

	default:
		return fmt.Errorf("unsupported signature ScVal type %v", creds.Signature.Type)
	}
}

func authEntriesToSlice(v Value) ([]xdr.SorobanAuthorizationEntry, bool) {
	if v == nil {
		return nil, true
	}
	if entries, ok := v.([]xdr.SorobanAuthorizationEntry); ok {
		return entries, true
	}
	return nil, false
}

func failMsg(t TB, msg string) bool {
	if t != nil {
		t.Helper()
		t.Errorf("%s", msg)
	}
	return false
}
