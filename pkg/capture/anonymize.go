package capture

import (
	"crypto/sha256"
	"encoding"
	"encoding/base64"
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

// Anonymize returns a copy of records with account addresses replaced by
// deterministic, valid mock Stellar accounts, as AnonymizeWithOptions does
// with the zero options: signature hints follow the pseudonyms, signatures
// are masked and the transaction hash and ledger are dropped.
func Anonymize(records []Record) ([]Record, error) {
	return AnonymizeWithOptions(records, AnonymizeOptions{})
}

// AnonymizeWithSeed is Anonymize with a seed mixed into the pseudonym
// derivation, so the same real address maps to a different fake one under a
// different seed while staying stable within one seed.
func AnonymizeWithSeed(records []Record, seed int64) ([]Record, error) {
	return AnonymizeWithOptions(records, AnonymizeOptions{Seed: seed})
}

// AnonymizeOptions tunes AnonymizeWithOptions. The zero value hides
// everything anonymization can hide; each field gives one thing back.
type AnonymizeOptions struct {
	// Seed is mixed into every pseudonym and filler, so the same real
	// account maps to a different fake one under a different seed.
	Seed int64
	// KeepSignatures leaves signature bytes as captured. They still verify
	// against the real signers' keys, so a reader can test which accounts
	// signed; the hints are rewritten either way.
	KeepSignatures bool
	// KeepProvenance keeps the transaction hash, the ledger and the ledger
	// key, which point straight at the original on a public explorer.
	KeepProvenance bool
}

// AnonymizeWithOptions returns a copy of records with every account address
// replaced by a deterministic, valid mock account. Equal addresses map to the
// same mock account across all records.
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
		if err := anonymizeValue(reflect.ValueOf(value.Raw), mappings, opts.Seed); err != nil {
			return nil, fmt.Errorf("masking addresses in %s: %w", out[i].Type, err)
		}
		values[i] = value.Raw
	}
	hints := pseudonymHints(mappings)
	for i := range out {
		maskSignatures(reflect.ValueOf(values[i]), hints, !opts.KeepSignatures, opts.Seed)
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
func maskSignatures(value reflect.Value, hints map[xdr.SignatureHint]xdr.SignatureHint, replace bool, seed int64) {
	if !value.IsValid() {
		return
	}
	switch value.Kind() {
	case reflect.Interface, reflect.Pointer:
		if !value.IsNil() {
			maskSignatures(value.Elem(), hints, replace, seed)
		}
	case reflect.Struct:
		if !value.CanAddr() {
			return
		}
		if sig, ok := value.Addr().Interface().(*xdr.DecoratedSignature); ok {
			maskSignature(sig, hints, replace, seed)
			return
		}
		for i := 0; i < value.NumField(); i++ {
			maskSignatures(value.Field(i), hints, replace, seed)
		}
	case reflect.Array, reflect.Slice:
		for i := 0; i < value.Len(); i++ {
			maskSignatures(value.Index(i), hints, replace, seed)
		}
	}
}

func maskSignature(sig *xdr.DecoratedSignature, hints map[xdr.SignatureHint]xdr.SignatureHint, replace bool, seed int64) {
	if mock, ok := hints[sig.Hint]; ok {
		sig.Hint = mock
	} else {
		// No pseudonym to follow, so the hint becomes filler: left as it
		// was, it narrows the signer to a handful of real accounts.
		digest := sha256.Sum256([]byte(fmt.Sprintf("stellar-focus-masked-hint:%d:%s", seed, hex.EncodeToString(sig.Hint[:]))))
		copy(sig.Hint[:], digest[:4])
	}
	if replace && len(sig.Signature) > 0 {
		sig.Signature = filler(fmt.Sprintf("stellar-focus-masked-signature:%d:%s", seed, hex.EncodeToString(sig.Signature)), len(sig.Signature))
	}
}

// filler derives n deterministic bytes from label.
func filler(label string, n int) []byte {
	out := make([]byte, 0, n+sha256.Size)
	for counter := 0; len(out) < n; counter++ {
		digest := sha256.Sum256([]byte(fmt.Sprintf("%s:%d", label, counter)))
		out = append(out, digest[:]...)
	}
	return out[:n]
}

// AnonymizeEnvelope replaces every account address in env with a
// deterministic, valid Stellar Ed25519 public key derived from seed and the
// original address.
//
// The derivation is a pure function of the two, so the same real account maps
// to the same pseudonym in every envelope and result — a payment's source and
// destination, an operation source, a fee-bump payer — without the caller
// having to carry a mapping table between calls. The input envelope is not
// modified.
func AnonymizeEnvelope(env *xdr.TransactionEnvelope, seed int64) *xdr.TransactionEnvelope {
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
	if err := anonymizeValue(root.Elem(), make(map[string]string), seed); err != nil {
		return env
	}
	anonymized, ok := root.Elem().Interface().(xdr.TransactionEnvelope)
	if !ok {
		return env
	}
	return &anonymized
}

func anonymizeValue(value reflect.Value, mappings map[string]string, seed int64) error {
	if !value.IsValid() {
		return nil
	}
	if value.Kind() == reflect.Interface || value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return nil
		}
		if value.Kind() == reflect.Pointer && value.CanInterface() {
			if err := anonymizeAddressUnion(value, mappings, seed); err != nil {
				return err
			}
			if isAddressUnion(value.Type().Elem()) {
				return nil
			}
		}
		return anonymizeValue(value.Elem(), mappings, seed)
	}
	switch value.Kind() {
	case reflect.Struct:
		if isAddressUnion(value.Type()) && value.CanAddr() {
			if err := anonymizeAddressUnion(value.Addr(), mappings, seed); err != nil {
				return err
			}
			return nil
		}
		for i := 0; i < value.NumField(); i++ {
			if err := anonymizeValue(value.Field(i), mappings, seed); err != nil {
				return err
			}
		}
	case reflect.Array, reflect.Slice:
		for i := 0; i < value.Len(); i++ {
			if err := anonymizeValue(value.Index(i), mappings, seed); err != nil {
				return err
			}
		}
	case reflect.Map:
		iter := value.MapRange()
		for iter.Next() {
			mapValue := reflect.New(value.Type().Elem()).Elem()
			mapValue.Set(iter.Value())
			if err := anonymizeValue(mapValue, mappings, seed); err != nil {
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

func anonymizeAddressUnion(value reflect.Value, mappings map[string]string, seed int64) error {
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
		return setMockedAddress(value, union, address, mappings, seed)
	}
	return nil
}

func setMockedAddress(value reflect.Value, union any, address string, mappings map[string]string, seed int64) error {
	mockAddress, ok := mappings[address]
	if !ok {
		var err error
		mockAddress, err = mockAccount(address, seed)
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

func mockAccount(address string, seed int64) (string, error) {
	input := fmt.Sprintf("stellar-focus-masked-account:%d:%s", seed, address)
	digest := sha256.Sum256([]byte(input))
	mock, err := strkey.Encode(strkey.VersionByteAccountID, digest[:])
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
