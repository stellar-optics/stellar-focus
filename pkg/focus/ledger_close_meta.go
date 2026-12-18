package focus

import (
	"encoding"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"

	"github.com/stellar-optics/stellar-xdr-lens/pkg/lens"
)

// LedgerCloseMeta is the record a ledger close leaves behind: every
// transaction it applied, the upgrades it carried, and the state-archival
// bookkeeping the protocol produced while closing it. A captured
// LedgerCloseMeta is the only fixture that can answer questions a transaction
// meta cannot — which keys were evicted, how large the live Soroban state is,
// whether an upgrade was applied — so these helpers decode one from any of
// the forms a test holds XDR in and read the arm it carries.
//
// LedgerCloseMeta has three arms. V0 records only the transactions and
// upgrades; V1 and V2 add the evicted keys and the live Soroban state size,
// and V2 records each transaction's result meta as TransactionResultMetaV1.
// An assertion that needs a field an arm does not have reports that rather
// than pretending the field was empty.

// ledgerTxEntry is one transaction a LedgerCloseMeta recorded, reduced to
// what the ledger-level helpers need.
type ledgerTxEntry struct {
	// hash identifies the transaction within the ledger.
	hash xdr.Hash
	// txMeta is the transaction's apply-phase meta.
	txMeta xdr.TransactionMeta
	// resultMetaV0 is the result meta as a V0/V1 ledger records it.
	resultMetaV0 *xdr.TransactionResultMeta
	// resultMetaV1 is the result meta as a V2 ledger records it.
	resultMetaV1 *xdr.TransactionResultMetaV1
}

// rawXDRBytes reduces a Value to the bytes of its XDR encoding.
//
// It accepts the forms every assertion in this package takes: base64 XDR, raw
// bytes, an xdr.* value, or a *lens.Value. Callers wrap the error with the
// type they wanted, so the message names what was expected.
func rawXDRBytes(v Value) ([]byte, error) {
	switch val := v.(type) {
	case nil:
		return nil, fmt.Errorf("value is nil")
	case string:
		payload := strings.TrimSpace(val)
		if payload == "" {
			return nil, fmt.Errorf("value is an empty string")
		}
		if raw, err := base64.StdEncoding.DecodeString(payload); err == nil {
			return raw, nil
		}
		if raw, err := base64.RawStdEncoding.DecodeString(payload); err == nil {
			return raw, nil
		}
		return nil, fmt.Errorf("%q is not valid base64 XDR", shorten(payload))
	case []byte:
		if len(val) == 0 {
			return nil, fmt.Errorf("value is an empty byte slice")
		}
		return val, nil
	case encoding.BinaryMarshaler:
		raw, err := val.MarshalBinary()
		if err != nil {
			return nil, fmt.Errorf("marshalling %T: %w", v, err)
		}
		return raw, nil
	default:
		return nil, fmt.Errorf(
			"unsupported type %T; expected base64 XDR, []byte or an xdr.* value", v)
	}
}

// decodeLedgerCloseMeta accepts a LedgerCloseMeta in every form a test holds
// one in.
func decodeLedgerCloseMeta(v Value) (xdr.LedgerCloseMeta, error) {
	switch val := v.(type) {
	case xdr.LedgerCloseMeta:
		return val, nil
	case *xdr.LedgerCloseMeta:
		if val == nil {
			return xdr.LedgerCloseMeta{}, fmt.Errorf("value is a nil *xdr.LedgerCloseMeta")
		}
		return *val, nil
	case lens.Value:
		return decodeLedgerCloseMeta(&val)
	case *lens.Value:
		if val == nil {
			return xdr.LedgerCloseMeta{}, fmt.Errorf("value is a nil *lens.Value")
		}
		if val.Type != "LedgerCloseMeta" {
			return xdr.LedgerCloseMeta{}, fmt.Errorf("value is a %s, want a LedgerCloseMeta", val.Type)
		}
		lcm, ok := val.Raw.(*xdr.LedgerCloseMeta)
		if !ok {
			return xdr.LedgerCloseMeta{}, fmt.Errorf("decoded %s value does not hold a LedgerCloseMeta", val.Type)
		}
		return *lcm, nil
	}

	raw, err := rawXDRBytes(v)
	if err != nil {
		return xdr.LedgerCloseMeta{}, err
	}
	var lcm xdr.LedgerCloseMeta
	if err := lcm.UnmarshalBinary(raw); err != nil {
		return xdr.LedgerCloseMeta{}, fmt.Errorf(
			"%w; pass a LedgerCloseMeta as base64 XDR, raw bytes or an xdr.LedgerCloseMeta", err)
	}
	return lcm, nil
}

// ledgerCloseMetaFrom decodes a LedgerCloseMeta argument and reports a test
// failure when it cannot.
func ledgerCloseMetaFrom(t TB, assertion string, v Value) (xdr.LedgerCloseMeta, bool) {
	t.Helper()

	var (
		lcm xdr.LedgerCloseMeta
		err error
	)
	if !guard(t, assertion, func() { lcm, err = decodeLedgerCloseMeta(v) }) {
		return xdr.LedgerCloseMeta{}, false
	}
	if err != nil {
		t.Errorf("%s: ledger close meta could not be read: %v", assertion, err)
		return xdr.LedgerCloseMeta{}, false
	}
	if err := validateLedgerCloseMeta(lcm); err != nil {
		t.Errorf("%s: ledger close meta could not be read: %v", assertion, err)
		return xdr.LedgerCloseMeta{}, false
	}
	return lcm, true
}

// validateLedgerCloseMeta reports a ledger whose version arm is missing, which
// a decoder will happily produce from a truncated value.
func validateLedgerCloseMeta(lcm xdr.LedgerCloseMeta) error {
	switch lcm.V {
	case 0:
		if lcm.V0 == nil {
			return fmt.Errorf("LedgerCloseMeta V0 is empty")
		}
	case 1:
		if lcm.V1 == nil {
			return fmt.Errorf("LedgerCloseMeta V1 is empty")
		}
	case 2:
		if lcm.V2 == nil {
			return fmt.Errorf("LedgerCloseMeta V2 is empty")
		}
	default:
		return fmt.Errorf("unsupported LedgerCloseMeta version %d", lcm.V)
	}
	return nil
}

// transactionHashFrom accepts a transaction hash as a hex string, an xdr.Hash,
// a [32]byte or 32 raw bytes.
func transactionHashFrom(v Value) (xdr.Hash, error) {
	switch val := v.(type) {
	case xdr.Hash:
		return val, nil
	case *xdr.Hash:
		if val == nil {
			return xdr.Hash{}, fmt.Errorf("value is a nil *xdr.Hash")
		}
		return *val, nil
	case [32]byte:
		return xdr.Hash(val), nil
	case []byte:
		if len(val) != len(xdr.Hash{}) {
			return xdr.Hash{}, fmt.Errorf("transaction hash is %d byte(s), want %d", len(val), len(xdr.Hash{}))
		}
		var hash xdr.Hash
		copy(hash[:], val)
		return hash, nil
	case string:
		text := strings.TrimSpace(val)
		text = strings.TrimPrefix(strings.TrimPrefix(text, "0x"), "0X")
		if len(text) != 2*len(xdr.Hash{}) {
			return xdr.Hash{}, fmt.Errorf(
				"%q is not a transaction hash; want %d hex characters", val, 2*len(xdr.Hash{}))
		}
		raw, err := hex.DecodeString(text)
		if err != nil {
			return xdr.Hash{}, fmt.Errorf("%q is not a transaction hash: %w", val, err)
		}
		var hash xdr.Hash
		copy(hash[:], raw)
		return hash, nil
	default:
		return xdr.Hash{}, fmt.Errorf(
			"unsupported type %T; expected a hex transaction hash, an xdr.Hash or 32 bytes", v)
	}
}

// ledgerUpgradeTypeNames maps the names a test may write for an upgrade to
// the protocol's discriminator.
var ledgerUpgradeTypeNames = map[string]xdr.LedgerUpgradeType{
	"version":                 xdr.LedgerUpgradeTypeLedgerUpgradeVersion,
	"protocol":                xdr.LedgerUpgradeTypeLedgerUpgradeVersion,
	"protocol_version":        xdr.LedgerUpgradeTypeLedgerUpgradeVersion,
	"ledger_version":          xdr.LedgerUpgradeTypeLedgerUpgradeVersion,
	"base_fee":                xdr.LedgerUpgradeTypeLedgerUpgradeBaseFee,
	"basefee":                 xdr.LedgerUpgradeTypeLedgerUpgradeBaseFee,
	"max_tx_set_size":         xdr.LedgerUpgradeTypeLedgerUpgradeMaxTxSetSize,
	"max_txset_size":          xdr.LedgerUpgradeTypeLedgerUpgradeMaxTxSetSize,
	"max_txsetsize":           xdr.LedgerUpgradeTypeLedgerUpgradeMaxTxSetSize,
	"base_reserve":            xdr.LedgerUpgradeTypeLedgerUpgradeBaseReserve,
	"basereserve":             xdr.LedgerUpgradeTypeLedgerUpgradeBaseReserve,
	"flags":                   xdr.LedgerUpgradeTypeLedgerUpgradeFlags,
	"config":                  xdr.LedgerUpgradeTypeLedgerUpgradeConfig,
	"max_soroban_tx_set_size": xdr.LedgerUpgradeTypeLedgerUpgradeMaxSorobanTxSetSize,
	"max_sorobantxset_size":   xdr.LedgerUpgradeTypeLedgerUpgradeMaxSorobanTxSetSize,
	"max_sorobantxsetsize":    xdr.LedgerUpgradeTypeLedgerUpgradeMaxSorobanTxSetSize,
}

// upgradeTypeFrom accepts an upgrade type as a name, an xdr.LedgerUpgradeType
// or a full xdr.LedgerUpgrade.
func upgradeTypeFrom(v Value) (xdr.LedgerUpgradeType, error) {
	switch val := v.(type) {
	case xdr.LedgerUpgradeType:
		return val, nil
	case *xdr.LedgerUpgradeType:
		if val == nil {
			return 0, fmt.Errorf("value is a nil *xdr.LedgerUpgradeType")
		}
		return *val, nil
	case xdr.LedgerUpgrade:
		return val.Type, nil
	case *xdr.LedgerUpgrade:
		if val == nil {
			return 0, fmt.Errorf("value is a nil *xdr.LedgerUpgrade")
		}
		return val.Type, nil
	case string:
		name := strings.ToLower(strings.TrimSpace(val))
		name = strings.NewReplacer("-", "_", " ", "_").Replace(name)
		name = strings.TrimPrefix(name, "ledgerupgradetype")
		name = strings.TrimPrefix(name, "ledger_upgrade_")
		name = strings.TrimPrefix(name, "_")
		if upgrade, ok := ledgerUpgradeTypeNames[name]; ok {
			return upgrade, nil
		}
		return 0, fmt.Errorf(
			"%q is not a ledger upgrade type; use one of protocol, base_fee, max_tx_set_size, "+
				"base_reserve, flags, config or max_soroban_tx_set_size", val)
	default:
		return 0, fmt.Errorf(
			"unsupported type %T; expected an upgrade type name, an xdr.LedgerUpgradeType or an xdr.LedgerUpgrade", v)
	}
}

// ledgerUpgradeTypeName renders an upgrade type the way a test writes it.
func ledgerUpgradeTypeName(upgrade xdr.LedgerUpgradeType) string {
	switch upgrade {
	case xdr.LedgerUpgradeTypeLedgerUpgradeVersion:
		return "protocol"
	case xdr.LedgerUpgradeTypeLedgerUpgradeBaseFee:
		return "base_fee"
	case xdr.LedgerUpgradeTypeLedgerUpgradeMaxTxSetSize:
		return "max_tx_set_size"
	case xdr.LedgerUpgradeTypeLedgerUpgradeBaseReserve:
		return "base_reserve"
	case xdr.LedgerUpgradeTypeLedgerUpgradeFlags:
		return "flags"
	case xdr.LedgerUpgradeTypeLedgerUpgradeConfig:
		return "config"
	case xdr.LedgerUpgradeTypeLedgerUpgradeMaxSorobanTxSetSize:
		return "max_soroban_tx_set_size"
	default:
		return upgrade.String()
	}
}

// ledgerTransactionEntries flattens a LedgerCloseMeta's transactions across
// all three arms.
func ledgerTransactionEntries(lcm xdr.LedgerCloseMeta) ([]ledgerTxEntry, error) {
	switch lcm.V {
	case 0:
		if lcm.V0 == nil {
			return nil, fmt.Errorf("LedgerCloseMeta V0 is empty")
		}
		out := make([]ledgerTxEntry, 0, len(lcm.V0.TxProcessing))
		for i := range lcm.V0.TxProcessing {
			m := &lcm.V0.TxProcessing[i]
			out = append(out, ledgerTxEntry{
				hash:         m.Result.TransactionHash,
				txMeta:       m.TxApplyProcessing,
				resultMetaV0: m,
			})
		}
		return out, nil
	case 1:
		if lcm.V1 == nil {
			return nil, fmt.Errorf("LedgerCloseMeta V1 is empty")
		}
		out := make([]ledgerTxEntry, 0, len(lcm.V1.TxProcessing))
		for i := range lcm.V1.TxProcessing {
			m := &lcm.V1.TxProcessing[i]
			out = append(out, ledgerTxEntry{
				hash:         m.Result.TransactionHash,
				txMeta:       m.TxApplyProcessing,
				resultMetaV0: m,
			})
		}
		return out, nil
	case 2:
		if lcm.V2 == nil {
			return nil, fmt.Errorf("LedgerCloseMeta V2 is empty")
		}
		out := make([]ledgerTxEntry, 0, len(lcm.V2.TxProcessing))
		for i := range lcm.V2.TxProcessing {
			m := &lcm.V2.TxProcessing[i]
			out = append(out, ledgerTxEntry{
				hash:         m.Result.TransactionHash,
				txMeta:       m.TxApplyProcessing,
				resultMetaV1: m,
			})
		}
		return out, nil
	default:
		return nil, fmt.Errorf("unsupported LedgerCloseMeta version %d", lcm.V)
	}
}

// ledgerTransactionEntry finds the transaction with the given hash.
func ledgerTransactionEntry(lcm xdr.LedgerCloseMeta, hash xdr.Hash) (ledgerTxEntry, bool, error) {
	entries, err := ledgerTransactionEntries(lcm)
	if err != nil {
		return ledgerTxEntry{}, false, err
	}
	for _, entry := range entries {
		if entry.hash == hash {
			return entry, true, nil
		}
	}
	return ledgerTxEntry{}, false, nil
}

// ledgerEvictedKeys reports the keys a ledger evicted, and whether the arm
// records them at all.
func ledgerEvictedKeys(lcm xdr.LedgerCloseMeta) ([]xdr.LedgerKey, bool) {
	switch lcm.V {
	case 1:
		if lcm.V1 != nil {
			return lcm.V1.EvictedKeys, true
		}
	case 2:
		if lcm.V2 != nil {
			return lcm.V2.EvictedKeys, true
		}
	}
	return nil, false
}

// ledgerLiveSorobanStateSize reports the live Soroban state size a ledger
// recorded, and whether the arm records it at all.
func ledgerLiveSorobanStateSize(lcm xdr.LedgerCloseMeta) (uint64, bool) {
	switch lcm.V {
	case 1:
		if lcm.V1 != nil {
			return uint64(lcm.V1.TotalByteSizeOfLiveSorobanState), true
		}
	case 2:
		if lcm.V2 != nil {
			return uint64(lcm.V2.TotalByteSizeOfLiveSorobanState), true
		}
	}
	return 0, false
}

// ledgerUpgrades reports the upgrades a ledger applied, and whether the arm
// records them at all.
func ledgerUpgrades(lcm xdr.LedgerCloseMeta) ([]xdr.UpgradeEntryMeta, bool) {
	switch lcm.V {
	case 0:
		if lcm.V0 != nil {
			return lcm.V0.UpgradesProcessing, true
		}
	case 1:
		if lcm.V1 != nil {
			return lcm.V1.UpgradesProcessing, true
		}
	case 2:
		if lcm.V2 != nil {
			return lcm.V2.UpgradesProcessing, true
		}
	}
	return nil, false
}

// safeLedgerSequence reads a ledger sequence without panicking on a malformed
// union arm, for use in error messages.
func safeLedgerSequence(lcm xdr.LedgerCloseMeta) (seq uint32) {
	defer func() {
		if recover() != nil {
			seq = 0
		}
	}()
	return lcm.LedgerSequence()
}

// TransactionMetaFromLedger returns the apply-phase TransactionMeta of the
// transaction with the given hash, as base64 XDR.
//
// It accepts any LedgerCloseMeta — V0, V1 or V2 — and a transaction hash as a
// hex string, an xdr.Hash or 32 raw bytes. The result is in the form every
// assertion accepts, so it can be handed straight to one:
//
//	meta, err := focus.TransactionMetaFromLedger(lcm, txHash)
//	if err != nil {
//		t.Fatal(err)
//	}
//	focus.AssertBalanceChanged(t, meta, source, "native", -100)
//
// A transaction the ledger does not record is an error rather than an empty
// value, because a check that silently compared nothing is a check that
// always passes.
func TransactionMetaFromLedger(lcm Value, txHash Value) (Value, error) {
	meta, err := decodeLedgerCloseMeta(lcm)
	if err != nil {
		return nil, fmt.Errorf("reading the ledger close meta: %w", err)
	}
	hash, err := transactionHashFrom(txHash)
	if err != nil {
		return nil, fmt.Errorf("reading the transaction hash: %w", err)
	}
	entry, found, err := ledgerTransactionEntry(meta, hash)
	if err != nil {
		return nil, fmt.Errorf("reading the ledger's transactions: %w", err)
	}
	if !found {
		return nil, fmt.Errorf("transaction %s is not in ledger %d",
			hex.EncodeToString(hash[:]), safeLedgerSequence(meta))
	}
	return xdr.MarshalBase64(&entry.txMeta)
}

// TxResultMeta returns the transaction result meta of the transaction with
// the given hash, as base64 XDR.
//
// The result meta carries the fee-phase and post-apply fee-phase ledger
// changes as well as the apply-phase meta, which is what a balance assertion
// needs to account for the fee a transaction was charged. V0 and V1 ledgers
// record it as a TransactionResultMeta; V2 ledgers record it as a
// TransactionResultMetaV1. Both are accepted by the balance and ledger-change
// assertions.
//
// It accepts the same ledger and hash forms as TransactionMetaFromLedger.
func TxResultMeta(lcm Value, txHash Value) (Value, error) {
	meta, err := decodeLedgerCloseMeta(lcm)
	if err != nil {
		return nil, fmt.Errorf("reading the ledger close meta: %w", err)
	}
	hash, err := transactionHashFrom(txHash)
	if err != nil {
		return nil, fmt.Errorf("reading the transaction hash: %w", err)
	}
	entry, found, err := ledgerTransactionEntry(meta, hash)
	if err != nil {
		return nil, fmt.Errorf("reading the ledger's transactions: %w", err)
	}
	if !found {
		return nil, fmt.Errorf("transaction %s is not in ledger %d",
			hex.EncodeToString(hash[:]), safeLedgerSequence(meta))
	}
	if entry.resultMetaV1 != nil {
		return xdr.MarshalBase64(entry.resultMetaV1)
	}
	if entry.resultMetaV0 != nil {
		return xdr.MarshalBase64(entry.resultMetaV0)
	}
	return nil, fmt.Errorf("transaction %s has no result meta", hex.EncodeToString(hash[:]))
}
