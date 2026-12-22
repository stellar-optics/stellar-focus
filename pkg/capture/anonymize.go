package capture

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"reflect"
	"strings"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

type addressGetter interface {
	GetAddress() (string, error)
}

type addressSetter interface {
	SetAddress(string) error
}

// keySize is the length, in bytes, of the HMAC key used to derive mock
// addresses. 32 bytes (256 bits) matches the output size of the underlying
// hash and leaves no practical margin for a dictionary or brute-force attack
// against the key itself.
const keySize = 32

// Anonymize returns a copy of records with account addresses replaced by
// deterministic, valid mock Stellar accounts. Equal addresses map to the
// same mock account across all records. Non-address signer keys are unchanged.
//
// A fresh, cryptographically random key is generated for each call, so the
// mapping from real address to mock address is not reproducible across
// calls and cannot be recovered by an attacker building a dictionary of
// hashes of known addresses. Call AnonymizeWithKey directly if a stable,
// reproducible mapping is required (e.g. across repeated golden runs) --
// callers must then keep that key secret, since anyone holding it can
// de-anonymize the fixtures it produced.
func Anonymize(records []Record) ([]Record, error) {
	key := make([]byte, keySize)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("generating anonymization key: %w", err)
	}
	return AnonymizeWithKey(records, key)
}

// AnonymizeWithSeed is Anonymize with a seed mixed into the pseudonym
// derivation.
//
// Deprecated: an int64 seed is not a secret -- it is typically a small,
// guessable value (the default is 0), which lets an attacker who knows or
// guesses the seed de-anonymize fixtures by hashing a dictionary of known
// Stellar addresses. Use AnonymizeWithKey with a cryptographically random
// key (e.g. generated once with crypto/rand and stored out of band) for a
// reproducible mapping that is actually resistant to that attack. This
// wrapper derives a key from the seed for one release of backward
// compatibility and will be removed afterward.
func AnonymizeWithSeed(records []Record, seed int64) ([]Record, error) {
	return AnonymizeWithKey(records, keyFromSeed(seed))
}

// AnonymizeWithKey is Anonymize with an explicit HMAC key mixed into the
// pseudonym derivation, so the same real address maps to a different fake
// one under a different key while staying stable within one key. The key
// should be generated with a cryptographically secure random source (e.g.
// crypto/rand) and kept secret: anyone holding it can recompute the mapping
// for any known address and de-anonymize fixtures produced with it. It is
// AnonymizeWithOptions with only the key set.
func AnonymizeWithKey(records []Record, key []byte) ([]Record, error) {
	return AnonymizeWithOptions(records, AnonymizeOptions{Key: key})
}

// AnonymizeOptions tunes AnonymizeWithOptions. The zero value hides
// everything anonymization can hide; each field gives one thing back.
type AnonymizeOptions struct {
	// Key is the secret mixed into every pseudonym and filler, so the same
	// real account maps to a different fake one under a different key. Nil
	// means a fresh random key for the call, as Anonymize does.
	Key []byte
	// KeepSignatures leaves signature bytes as captured. They still verify
	// against the real signers' keys, so a reader can test which accounts
	// signed; the hints are rewritten either way.
	KeepSignatures bool
	// KeepProvenance keeps the transaction hash, the ledger and the ledger
	// key, which point straight at the original on a public explorer.
	KeepProvenance bool
}

// AnonymizeWithOptions returns a copy of records with every account address
// replaced by a valid mock account, deterministic under opts.Key. Equal
// addresses map to the same mock account across all records.
//
// An address is not the only thing that identifies an account, so it also:
//
//   - rewrites each DecoratedSignature hint, the last four bytes of the
//     signer's public key, to the hint of the pseudonym that replaced that
//     signer, or to deterministic filler when the signer appears nowhere
//     else in the records (a co-signer, a pre-auth or hash-x signer);
//   - replaces signature bytes with deterministic filler, unless
//     KeepSignatures, because real signatures verify against the real keys;
//   - drops the transaction hash and ledger from each record and from its
//     description, unless KeepProvenance, because they locate the original.
//
// Amounts, assets, contract IDs, memos and timing are not touched: they can
// still narrow an anonymized fixture down to its source. The records are
// marked Anonymized, and SignaturesMasked when signatures were replaced.
func AnonymizeWithOptions(records []Record, opts AnonymizeOptions) ([]Record, error) {
	key := opts.Key
	if key == nil {
		key = make([]byte, keySize)
		if _, err := rand.Read(key); err != nil {
			return nil, fmt.Errorf("generating anonymization key: %w", err)
		}
	}
	out := append([]Record(nil), records...)
	mappings := make(map[string]string)
	values := make([]any, len(out))
	// Every address is mapped before any hint is rewritten, so a signature
	// in one record can follow a signer first seen in a later one.
	for i := range out {
		value, err := lens.DecodeAs(out[i].XDR, out[i].Type)
		if err != nil {
			return nil, fmt.Errorf("decoding %s for anonymization: %w", out[i].Type, err)
		}
		if err := anonymizeValue(reflect.ValueOf(value.Raw), mappings, key); err != nil {
			return nil, fmt.Errorf("masking addresses in %s: %w", out[i].Type, err)
		}
		values[i] = value.Raw
	}
	hints := pseudonymHints(mappings)
	for i := range out {
		maskSignatures(reflect.ValueOf(values[i]), hints, !opts.KeepSignatures, key)
		marshaler, ok := values[i].(encoding.BinaryMarshaler)
		if !ok {
			return nil, fmt.Errorf("XDR value %s cannot be encoded", out[i].Type)
		}
		encoded, err := marshaler.MarshalBinary()
		if err != nil {
			return nil, fmt.Errorf("encoding anonymized %s: %w", out[i].Type, err)
		}
		out[i].XDR = base64.StdEncoding.EncodeToString(encoded)
		out[i].Anonymized = true
		out[i].SignaturesMasked = !opts.KeepSignatures
		if opts.KeepProvenance {
			out[i].ProvenanceKept = true
		} else {
			out[i] = dropProvenance(out[i])
		}
	}
	return out, nil
}

// keyFromSeed derives an HMAC key from a legacy int64 seed, for
// AnonymizeWithSeed and AnonymizeEnvelope's backward-compatible path. The
// derivation itself does not add entropy beyond the seed's 64 bits, so it
// does not make a guessed or default (0) seed safe -- only a real random key
// passed to AnonymizeWithKey/AnonymizeEnvelopeWithKey is safe against a
// dictionary attack.
func keyFromSeed(seed int64) []byte {
	var seedBytes [8]byte
	binary.BigEndian.PutUint64(seedBytes[:], uint64(seed))
	mac := hmac.New(sha256.New, []byte("stellar-focus-legacy-seed-key"))
	mac.Write(seedBytes[:])
	return mac.Sum(nil)
}

// dropProvenance removes what locates r on the chain: the hash, the ledger,
// the ledger key, and their mentions in the description.
func dropProvenance(r Record) Record {
	for _, located := range []string{r.TxHash, r.LedgerKey} {
		if located != "" {
			r.Description = strings.ReplaceAll(r.Description, located, "(removed by anonymization)")
		}
	}
	r.TxHash, r.LedgerKey, r.Ledger = "", "", 0
	r.ProvenanceKept = false
	return r
}

// pseudonymHints maps the signature hint of every replaced account to the
// hint of its pseudonym. A hint is the last four bytes of an Ed25519 key.
func pseudonymHints(mappings map[string]string) map[xdr.SignatureHint]xdr.SignatureHint {
	hints := make(map[xdr.SignatureHint]xdr.SignatureHint, len(mappings))
	for real, mock := range mappings {
		realKey, ok := ed25519Key(real)
		if !ok {
			continue
		}
		mockKey, ok := ed25519Key(mock)
		if !ok {
			continue
		}
		hints[hintOf(realKey)] = hintOf(mockKey)
	}
	return hints
}

// ed25519Key returns the public key inside an account (G) or muxed (M)
// address.
func ed25519Key(address string) ([]byte, bool) {
	version, err := strkey.Version(address)
	if err != nil || (version != strkey.VersionByteAccountID && version != strkey.VersionByteMuxedAccount) {
		return nil, false
	}
	raw, err := strkey.Decode(version, address)
	if err != nil || len(raw) < 32 {
		return nil, false
	}
	return raw[:32], true
}

func hintOf(key []byte) xdr.SignatureHint {
	var hint xdr.SignatureHint
	copy(hint[:], key[len(key)-4:])
	return hint
}

// maskSignatures rewrites every DecoratedSignature under value: the hint to
// its pseudonym's (or filler), and, when replace is set, the signature bytes
// to filler of the same length.
func maskSignatures(value reflect.Value, hints map[xdr.SignatureHint]xdr.SignatureHint, replace bool, key []byte) {
	if !value.IsValid() {
		return
	}
	switch value.Kind() {
	case reflect.Interface, reflect.Pointer:
		if !value.IsNil() {
			maskSignatures(value.Elem(), hints, replace, key)
		}
	case reflect.Struct:
		if !value.CanAddr() {
			return
		}
		if sig, ok := value.Addr().Interface().(*xdr.DecoratedSignature); ok {
			maskSignature(sig, hints, replace, key)
			return
		}
		for i := 0; i < value.NumField(); i++ {
			maskSignatures(value.Field(i), hints, replace, key)
		}
	case reflect.Array, reflect.Slice:
		for i := 0; i < value.Len(); i++ {
			maskSignatures(value.Index(i), hints, replace, key)
		}
	}
}

func maskSignature(sig *xdr.DecoratedSignature, hints map[xdr.SignatureHint]xdr.SignatureHint, replace bool, key []byte) {
	if mock, ok := hints[sig.Hint]; ok {
		sig.Hint = mock
	} else {
		// No pseudonym to follow, so the hint becomes filler: left as it
		// was, it narrows the signer to a handful of real accounts.
		copy(sig.Hint[:], filler(key, "stellar-focus-masked-hint:"+hex.EncodeToString(sig.Hint[:]), 4))
	}
	if replace && len(sig.Signature) > 0 {
		sig.Signature = filler(key, "stellar-focus-masked-signature:"+hex.EncodeToString(sig.Signature), len(sig.Signature))
	}
}

// filler derives n deterministic bytes from label, keyed by key like the
// pseudonyms are.
func filler(key []byte, label string, n int) []byte {
	out := make([]byte, 0, n+sha256.Size)
	for counter := 0; len(out) < n; counter++ {
		mac := hmac.New(sha256.New, key)
		fmt.Fprintf(mac, "%s:%d", label, counter)
		out = mac.Sum(out)
	}
	return out[:n]
}

// AnonymizeEnvelope replaces every account address in env with a
// deterministic, valid Stellar Ed25519 public key derived from seed and the
// original address.
//
// Deprecated: see AnonymizeWithSeed -- a seed is not a secret. Use
// AnonymizeEnvelopeWithKey with a cryptographically random key instead. This
// wrapper derives a key from the seed for one release of backward
// compatibility and will be removed afterward.
func AnonymizeEnvelope(env *xdr.TransactionEnvelope, seed int64) *xdr.TransactionEnvelope {
	return AnonymizeEnvelopeWithKey(env, keyFromSeed(seed))
}

// AnonymizeEnvelopeWithKey replaces every account address in env with a
// deterministic, valid Stellar Ed25519 public key derived from key and the
// original address.
//
// The derivation is a pure function of the two, so the same real account maps
// to the same pseudonym in every envelope and result — a payment's source and
// destination, an operation source, a fee-bump payer — without the caller
// having to carry a mapping table between calls. The input envelope is not
// modified. key should be generated with a cryptographically secure random
// source and kept secret.
func AnonymizeEnvelopeWithKey(env *xdr.TransactionEnvelope, key []byte) *xdr.TransactionEnvelope {
	if env == nil {
		return nil
	}
	raw, err := env.MarshalBinary()
	if err != nil {
		return env
	}
	var out xdr.TransactionEnvelope
	if err := out.UnmarshalBinary(raw); err != nil {
		return env
	}
	// The pointer makes every field addressable, so the walk can set the
	// union arms it finds.
	root := reflect.New(reflect.TypeOf(out))
	root.Elem().Set(reflect.ValueOf(out))
	if err := anonymizeValue(root.Elem(), make(map[string]string), key); err != nil {
		return env
	}
	anonymized, ok := root.Elem().Interface().(xdr.TransactionEnvelope)
	if !ok {
		return env
	}
	return &anonymized
}

func anonymizeValue(value reflect.Value, mappings map[string]string, key []byte) error {
	if !value.IsValid() {
		return nil
	}
	if value.Kind() == reflect.Interface || value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil
		}
		if value.Kind() == reflect.Pointer && value.CanInterface() {
			if err := anonymizeAddressUnion(value, mappings, key); err != nil {
				return err
			}
			if isAddressUnion(value.Type().Elem()) {
				return nil
			}
		}
		return anonymizeValue(value.Elem(), mappings, key)
	}
	switch value.Kind() {
	case reflect.Struct:
		if isAddressUnion(value.Type()) && value.CanAddr() {
			if err := anonymizeAddressUnion(value.Addr(), mappings, key); err != nil {
				return err
			}
			return nil
		}
		for i := 0; i < value.NumField(); i++ {
			if err := anonymizeValue(value.Field(i), mappings, key); err != nil {
				return err
			}
		}
	case reflect.Array, reflect.Slice:
		for i := 0; i < value.Len(); i++ {
			if err := anonymizeValue(value.Index(i), mappings, key); err != nil {
				return err
			}
		}
	case reflect.Map:
		iter := value.MapRange()
		for iter.Next() {
			mapValue := reflect.New(value.Type().Elem()).Elem()
			mapValue.Set(iter.Value())
			if err := anonymizeValue(mapValue, mappings, key); err != nil {
				return err
			}
			value.SetMapIndex(iter.Key(), mapValue)
		}
	}
	return nil
}

func isAddressUnion(valueType reflect.Type) bool {
	if valueType.PkgPath() != "github.com/stellar/go-stellar-sdk/xdr" {
		return false
	}
	switch valueType.Name() {
	case "AccountId", "MuxedAccount", "SignerKey":
		return true
	default:
		return false
	}
}

func anonymizeAddressUnion(value reflect.Value, mappings map[string]string, key []byte) error {
	if !isAddressUnion(value.Type().Elem()) || !value.Elem().CanAddr() {
		return nil
	}
	union := value.Elem().Addr().Interface()
	getter, ok := union.(addressGetter)
	if !ok {
		return nil
	}
	// A union that does not resolve to an address has nothing to anonymise.
	// Both the unreadable and the empty case are left untouched rather than
	// reported, so the surrounding walk carries on with the rest of the
	// record; the address is only mocked when it could actually be read.
	address, err := getter.GetAddress()
	if err == nil && address != "" {
		return setMockedAddress(value, union, address, mappings, key)
	}
	return nil
}

func setMockedAddress(value reflect.Value, union any, address string, mappings map[string]string, key []byte) error {
	mockAddress, ok := mappings[address]
	if !ok {
		var err error
		mockAddress, err = mockAccount(address, key)
		if err != nil {
			return err
		}
		mappings[address] = mockAddress
	}

	if value.Type().Elem().Name() == "MuxedAccount" {
		return setMuxedAccountKey(value.Elem(), mockAddress)
	}
	setter, ok := union.(addressSetter)
	if !ok {
		return nil
	}
	return setter.SetAddress(mockAddress)
}

// mockAccount derives a deterministic, valid mock account address from an
// HMAC-SHA256 of the real address keyed by key. Using a keyed MAC rather than
// an unkeyed hash of the address (optionally salted by a low-entropy, often
// default/guessable seed) means an attacker without key cannot build a
// dictionary of known addresses and match it against published pseudonyms.
func mockAccount(address string, key []byte) (string, error) {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("stellar-focus-masked-account:"))
	mac.Write([]byte(address))
	digest := mac.Sum(nil)
	mock, err := strkey.Encode(strkey.VersionByteAccountID, digest)
	if err != nil {
		return "", fmt.Errorf("encoding mock account: %w", err)
	}
	return mock, nil
}

func setMuxedAccountKey(value reflect.Value, address string) error {
	decoded, err := strkey.Decode(strkey.VersionByteAccountID, address)
	if err != nil {
		return fmt.Errorf("decoding mock account: %w", err)
	}
	key := value.FieldByName("Ed25519")
	if key.IsNil() {
		muxed := value.FieldByName("Med25519")
		if muxed.IsNil() {
			return nil
		}
		key = muxed.Elem().FieldByName("Ed25519")
	}
	for i, b := range decoded {
		key.Elem().Index(i).SetUint(uint64(b))
	}
	return nil
}
