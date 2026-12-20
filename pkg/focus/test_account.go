package focus

import (
	"crypto/hmac"
	"crypto/sha256"

	"github.com/stellar/go-stellar-sdk/keypair"
)

// TestAccount test-only keypair derivation.
//
// Tests that need a Stellar account currently hand-roll key generation or
// paste a strkey literal into source. A random key makes a fixture
// non-deterministic across runs; a pasted key risks being, or looking like,
// a real secret.
//
// TestAccount derives a full keypair deterministically from name: the same
// name always produces the same keypair, on every platform and every run,
// because the derivation is a fixed HMAC-SHA256 over the name with a
// constant, published key — there is no randomness and no hidden per-machine
// state. Different names produce different, effectively unrelated keys.
//
// # Never use this for real funds
//
// The derivation is public and the "secret" key it produces is deterministic
// from a short string, so anyone who knows (or guesses) name can recompute
// the same keypair. TestAccount keys must never custody real value on any
// network, including testnet accounts a test intends to keep. Treat every
// TestAccount keypair as having no real secret.
const testAccountDerivationKey = "github.com/stellar-optics/stellar-focus/pkg/focus.TestAccount"

// TestAccount derives a deterministic, test-only keypair from name.
//
// The same name always yields the same keypair, so a fixture built with
// TestAccount("alice") is reproducible across machines, operating systems
// and Go versions without being checked in as a literal strkey. See the
// package-level TestAccount docs for why this must never be used for real
// funds.
func TestAccount(name string) *keypair.Full {
	mac := hmac.New(sha256.New, []byte(testAccountDerivationKey))
	mac.Write([]byte(name))
	sum := mac.Sum(nil)

	var seed [32]byte
	copy(seed[:], sum[:32])

	kp, err := keypair.FromRawSeed(seed)
	if err != nil {
		// FromRawSeed only fails for a seed of the wrong length; a 32-byte
		// HMAC-SHA256 sum is always exactly that, so this is unreachable.
		panic("focus: TestAccount: " + err.Error())
	}
	return kp
}

// TestAccountAddress derives the same keypair as TestAccount(name) and
// returns only its public address, for call sites that never need to sign.
func TestAccountAddress(name string) string {
	return TestAccount(name).Address()
}
