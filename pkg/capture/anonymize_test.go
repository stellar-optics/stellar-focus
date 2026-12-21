package capture_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stellar/go-stellar-sdk/keypair"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-focus/internal/fakesource"
	"github.com/stellar-optics/stellar-focus/pkg/capture"
	"github.com/stellar-optics/stellar-focus/pkg/golden"
)

func TestAnonymizeUsesARandomKeyPerCallAndDoesNotMutateInput(t *testing.T) {
	t.Parallel()

	original := capture.Record{Type: "TransactionEnvelope", XDR: envelopeXDR(t)}
	first, err := capture.Anonymize([]capture.Record{original})
	if err != nil {
		t.Fatalf("Anonymize() error = %v", err)
	}
	second, err := capture.Anonymize([]capture.Record{original})
	if err != nil {
		t.Fatalf("second Anonymize() error = %v", err)
	}
	// Anonymize generates a fresh random key on every call, so the default,
	// no-key path must not be reproducible: that is exactly what keeps it
	// safe from a dictionary attack against a fixed/guessable key.
	if first[0].XDR == second[0].XDR {
		t.Fatal("Anonymize() produced the same pseudonym across two calls; the default key must be random per call")
	}
	if original.XDR != envelopeXDR(t) {
		t.Fatal("Anonymize() modified its input records")
	}
	if first[0].XDR == original.XDR {
		t.Fatal("Anonymize() did not change an address-bearing envelope")
	}

	before, err := golden.Build(original.XDR, original.Type, "", nil)
	if err != nil {
		t.Fatalf("building original fixture: %v", err)
	}
	after, err := golden.Build(first[0].XDR, first[0].Type, "", nil)
	if err != nil {
		t.Fatalf("building anonymized fixture: %v", err)
	}
	addresses := regexp.MustCompile(`G[A-Z2-7]{55}`).FindAll(before.Decoded, -1)
	if len(addresses) == 0 {
		t.Fatal("test envelope contains no public account address")
	}
	for _, address := range addresses {
		if strings.Contains(string(after.Decoded), string(address)) {
			t.Errorf("anonymized fixture still contains address %s", address)
		}
	}
}

// selfPayingEnvelope has the same account as its source and its destination,
// which is the relationship a pseudonymizer has to preserve.
func selfPayingEnvelope(t *testing.T) (*xdr.TransactionEnvelope, string) {
	t.Helper()
	kp, err := keypair.FromRawSeed([32]byte{9, 9, 9})
	if err != nil {
		t.Fatalf("building keypair: %v", err)
	}
	address := kp.Address()
	amount := xdr.Int64(100)

	return &xdr.TransactionEnvelope{
		Type: xdr.EnvelopeTypeEnvelopeTypeTx,
		V1: &xdr.TransactionV1Envelope{
			Tx: xdr.Transaction{
				SourceAccount: xdr.MustMuxedAddress(address),
				Fee:           100,
				SeqNum:        1,
				Operations: []xdr.Operation{{
					Body: xdr.OperationBody{
						Type: xdr.OperationTypePayment,
						PaymentOp: &xdr.PaymentOp{
							Destination: xdr.MustMuxedAddress(address),
							Asset:       xdr.Asset{Type: xdr.AssetTypeAssetTypeNative},
							Amount:      amount,
						},
					},
				}},
			},
		},
	}, address
}

func TestAnonymizeEnvelopeProducesValidStrkeysAndPreservesRelationships(t *testing.T) {
	t.Parallel()

	env, original := selfPayingEnvelope(t)
	masked := capture.AnonymizeEnvelope(env, 42)

	if masked == nil {
		t.Fatal("AnonymizeEnvelope() returned nil")
	}
	if masked == env {
		t.Fatal("AnonymizeEnvelope() returned the input envelope")
	}

	source, err := masked.V1.Tx.SourceAccount.GetAddress()
	if err != nil {
		t.Fatalf("reading masked source: %v", err)
	}
	destination, err := masked.V1.Tx.Operations[0].Body.PaymentOp.Destination.GetAddress()
	if err != nil {
		t.Fatalf("reading masked destination: %v", err)
	}

	if source != destination {
		t.Errorf("same account mapped to different pseudonyms: source %s, destination %s", source, destination)
	}
	if source == original {
		t.Error("AnonymizeEnvelope() left the real address in place")
	}
	if _, err := strkey.Decode(strkey.VersionByteAccountID, source); err != nil {
		t.Errorf("pseudonym %s is not a valid Ed25519 account strkey: %v", source, err)
	}

	// The input must not be mutated; a caller that still holds it should see
	// the real address.
	unmasked, err := env.V1.Tx.SourceAccount.GetAddress()
	if err != nil {
		t.Fatalf("reading input source: %v", err)
	}
	if unmasked != original {
		t.Errorf("AnonymizeEnvelope() mutated its input: source is now %s, want %s", unmasked, original)
	}

	// Same seed, same pseudonym: the mapping is deterministic across calls and
	// therefore across separate envelopes and results.
	again := capture.AnonymizeEnvelope(env, 42)
	want, err := xdr.MarshalBase64(masked)
	if err != nil {
		t.Fatalf("encoding masked envelope: %v", err)
	}
	got, err := xdr.MarshalBase64(again)
	if err != nil {
		t.Fatalf("encoding second masked envelope: %v", err)
	}
	if got != want {
		t.Error("the same seed produced a different pseudonym")
	}

	// A different seed produces a different pseudonym for the same account.
	other := capture.AnonymizeEnvelope(env, 43)
	otherSource, err := other.V1.Tx.SourceAccount.GetAddress()
	if err != nil {
		t.Fatalf("reading other source: %v", err)
	}
	if otherSource == source {
		t.Error("a different seed produced the same pseudonym")
	}
}

func TestAnonymizeEnvelopeNil(t *testing.T) {
	t.Parallel()
	if got := capture.AnonymizeEnvelope(nil, 1); got != nil {
		t.Fatalf("AnonymizeEnvelope(nil) = %v, want nil", got)
	}
}

func TestAnonymizeWithKeyIsDeterministicWithinOneKey(t *testing.T) {
	t.Parallel()

	original := capture.Record{Type: "TransactionEnvelope", XDR: envelopeXDR(t)}
	key := []byte("a fixed 32-byte test key!!!!!!!")

	first, err := capture.AnonymizeWithKey([]capture.Record{original}, key)
	if err != nil {
		t.Fatalf("AnonymizeWithKey() error = %v", err)
	}
	second, err := capture.AnonymizeWithKey([]capture.Record{original}, key)
	if err != nil {
		t.Fatalf("second AnonymizeWithKey() error = %v", err)
	}
	if first[0].XDR != second[0].XDR {
		t.Fatal("the same key produced different pseudonyms across calls")
	}

	otherKey := []byte("a different 32-byte test key!!!")
	third, err := capture.AnonymizeWithKey([]capture.Record{original}, otherKey)
	if err != nil {
		t.Fatalf("third AnonymizeWithKey() error = %v", err)
	}
	if first[0].XDR == third[0].XDR {
		t.Fatal("different keys produced the same pseudonym")
	}
}

// TestAnonymizeDefaultKeyResistsDictionaryAttack demonstrates that the
// vulnerability in #491 -- an attacker with a dictionary of known addresses
// recovering the pseudonym mapping because the derivation was an unkeyed
// hash salted only by a guessable (default 0) seed -- no longer holds: an
// attacker who knows every real address in the record but not the secret
// key used by Anonymize cannot reproduce a single pseudonym from the
// dictionary, because the default key is generated at random and never
// exposed.
func TestAnonymizeDefaultKeyResistsDictionaryAttack(t *testing.T) {
	t.Parallel()

	env, knownAddress := selfPayingEnvelope(t)
	envelopeBase64, err := xdr.MarshalBase64(env)
	if err != nil {
		t.Fatalf("encoding envelope: %v", err)
	}
	original := capture.Record{Type: "TransactionEnvelope", XDR: envelopeBase64}

	masked, err := capture.Anonymize([]capture.Record{original})
	if err != nil {
		t.Fatalf("Anonymize() error = %v", err)
	}

	// The attacker knows the address space (here, exactly the one real
	// address used above) and can compute the old, unkeyed derivation
	// ("stellar-focus-masked-account:<seed>:<address>") for every guessable
	// seed -- but has no way to recover the random key Anonymize actually
	// used, so none of those dictionary entries can appear in the output.
	dictionary := map[string]struct{}{}
	for seed := int64(0); seed < 1000; seed++ {
		input := fmt.Sprintf("stellar-focus-masked-account:%d:%s", seed, knownAddress)
		digest := sha256.Sum256([]byte(input))
		guess, err := strkey.Encode(strkey.VersionByteAccountID, digest[:])
		if err != nil {
			t.Fatalf("encoding dictionary guess: %v", err)
		}
		dictionary[guess] = struct{}{}
	}

	decoded, err := golden.Build(masked[0].XDR, masked[0].Type, "", nil)
	if err != nil {
		t.Fatalf("decoding anonymized fixture: %v", err)
	}
	for guess := range dictionary {
		if strings.Contains(string(decoded.Decoded), guess) {
			t.Fatalf("dictionary guess %s matched the anonymized output; default key is not resisting the attack", guess)
		}
	}
}

func TestAnonymizeRejectsInvalidXDR(t *testing.T) {
	t.Parallel()

	_, err := capture.Anonymize([]capture.Record{{Type: "TransactionEnvelope", XDR: "not-xdr"}})
	if err == nil {
		t.Fatal("Anonymize() accepted invalid XDR")
	}
}

// signedEnvelope is selfPayingEnvelope signed by its own account and by a
// co-signer that appears nowhere else in the transaction.
func signedEnvelope(t *testing.T) (*xdr.TransactionEnvelope, []*keypair.Full) {
	t.Helper()
	env, _ := selfPayingEnvelope(t)
	var signers []*keypair.Full
	for _, seed := range [][32]byte{{9, 9, 9}, {7, 7, 7}} {
		kp, err := keypair.FromRawSeed(seed)
		if err != nil {
			t.Fatalf("building keypair: %v", err)
		}
		sig, err := kp.SignDecorated([]byte("payload"))
		if err != nil {
			t.Fatalf("signing: %v", err)
		}
		env.V1.Signatures = append(env.V1.Signatures, sig)
		signers = append(signers, kp)
	}
	return env, signers
}

func anonymizeOne(t *testing.T, env *xdr.TransactionEnvelope, opts capture.AnonymizeOptions) *xdr.TransactionEnvelope {
	t.Helper()
	encoded, err := xdr.MarshalBase64(env)
	if err != nil {
		t.Fatalf("encoding: %v", err)
	}
	if opts.Key == nil {
		opts.Key = []byte("a-fixed-test-key-for-determinism")
	}
	out, err := capture.AnonymizeWithOptions([]capture.Record{{Type: "TransactionEnvelope", XDR: encoded}}, opts)
	if err != nil {
		t.Fatalf("AnonymizeWithOptions() error = %v", err)
	}
	var masked xdr.TransactionEnvelope
	if err := xdr.SafeUnmarshalBase64(out[0].XDR, &masked); err != nil {
		t.Fatalf("decoding anonymized envelope: %v", err)
	}
	return &masked
}

// TestAnonymizeLeavesNoKeySuffix scans the anonymized bytes for the four
// bytes a signature hint would give away, for the source account and for a
// co-signer the transaction never names, and for the signatures themselves.
func TestAnonymizeLeavesNoKeySuffix(t *testing.T) {
	t.Parallel()

	env, signers := signedEnvelope(t)
	masked := anonymizeOne(t, env, capture.AnonymizeOptions{})
	raw, err := masked.MarshalBinary()
	if err != nil {
		t.Fatalf("encoding: %v", err)
	}

	for _, kp := range signers {
		key := kp.Address()
		decoded := strkey.MustDecode(strkey.VersionByteAccountID, key)
		if bytes.Contains(raw, decoded[28:]) {
			t.Errorf("anonymized XDR still contains the last four bytes of %s", key)
		}
	}
	for i, sig := range env.V1.Signatures {
		if bytes.Contains(raw, sig.Signature) {
			t.Errorf("signature %d survived anonymization", i)
		}
		if got := masked.V1.Signatures[i].Signature; len(got) != len(sig.Signature) {
			t.Errorf("signature %d is %d bytes, want the original length %d", i, len(got), len(sig.Signature))
		}
	}

	// The source's hint follows its pseudonym, so the anonymized fixture is
	// still internally consistent about who signed.
	source := masked.V1.Tx.SourceAccount.ToAccountId()
	mockKey := strkey.MustDecode(strkey.VersionByteAccountID, source.Address())
	if !bytes.Equal(masked.V1.Signatures[0].Hint[:], mockKey[28:]) {
		t.Errorf("source signature hint = %x, want the pseudonym's %x", masked.V1.Signatures[0].Hint, mockKey[28:])
	}

	if again := anonymizeOne(t, env, capture.AnonymizeOptions{}); !reflect.DeepEqual(again, masked) {
		t.Error("anonymizing the same envelope twice gave different results")
	}
}

func TestAnonymizeCanKeepSignatures(t *testing.T) {
	t.Parallel()

	env, _ := signedEnvelope(t)
	masked := anonymizeOne(t, env, capture.AnonymizeOptions{KeepSignatures: true})
	for i, sig := range env.V1.Signatures {
		if !bytes.Equal(masked.V1.Signatures[i].Signature, sig.Signature) {
			t.Errorf("signature %d changed under KeepSignatures", i)
		}
		if masked.V1.Signatures[i].Hint == sig.Hint {
			t.Errorf("hint %d was left as captured; hints are rewritten either way", i)
		}
	}
}

// TestAnonymizeDropsProvenance covers the hash, ledger and endpoint that
// point at the original transaction, and KeepProvenance giving them back.
func TestAnonymizeDropsProvenance(t *testing.T) {
	t.Parallel()

	const hash = "2b2e276a8f99a2927580eca2c8d665c0adaef9526476f5549269798380a66648"
	src := fakesource.New(capture.NetworkTestnet, "https://private-node.example")
	record := capture.Record{
		Name: "envelope", Type: "TransactionEnvelope", XDR: envelopeXDR(t),
		Ledger: 1234, TxHash: hash, Description: "envelope of transaction " + hash,
	}

	tests := []struct {
		name string
		opts capture.AnonymizeOptions
		keep bool
	}{
		{name: "dropped by default", opts: capture.AnonymizeOptions{}},
		{name: "kept on request", opts: capture.AnonymizeOptions{KeepProvenance: true}, keep: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			masked, err := capture.AnonymizeWithOptions([]capture.Record{record}, tc.opts)
			if err != nil {
				t.Fatalf("AnonymizeWithOptions() error = %v", err)
			}
			fixtures, err := capture.Capture(context.Background(), src, masked, time.Unix(0, 0))
			if err != nil {
				t.Fatalf("Capture() error = %v", err)
			}
			p := fixtures[0].Captured
			if !p.Anonymized || !p.SignaturesMasked {
				t.Errorf("provenance = %+v, want anonymized with signatures masked", p)
			}
			encoded, err := json.Marshal(fixtures[0])
			if err != nil {
				t.Fatal(err)
			}
			kept := strings.Contains(string(encoded), hash)
			if kept != tc.keep {
				t.Errorf("hash in fixture = %v, want %v:\n%s", kept, tc.keep, encoded)
			}
			if (p.Ledger == 1234) != tc.keep || (p.Endpoint != "") != tc.keep {
				t.Errorf("ledger %d, endpoint %q; want them kept = %v", p.Ledger, p.Endpoint, tc.keep)
			}
		})
	}
}

func TestVerifyExplainsAnAnonymizedFixture(t *testing.T) {
	t.Parallel()

	f := &golden.Fixture{Type: "TransactionEnvelope", XDR: envelopeXDR(t), Captured: &golden.Provenance{
		Network: capture.NetworkTestnet, Anonymized: true, SignaturesMasked: true,
	}}
	res := capture.Verify(context.Background(), fakesource.New(capture.NetworkTestnet, ""), "x.golden.json", f)
	want := "fixture was anonymized, so it cannot be verified against the live network: " +
		"its accounts, signature hints and signatures were replaced, so no transaction on chain matches it; " +
		"capture it again without --mask-addresses to verify it"
	if res.Err == nil || res.Err.Error() != want {
		t.Errorf("Verify() error = %v\nwant %s", res.Err, want)
	}
}
