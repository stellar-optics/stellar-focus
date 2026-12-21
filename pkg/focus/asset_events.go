package focus

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"math/big"
	"strconv"
	"strings"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

// AssetEvent is implemented by the typed CAP-67 asset event matchers:
// TransferEvent, MintEvent, BurnEvent, and ClawbackEvent.
type AssetEvent interface {
	isAssetEvent()
	kind() string
	contractID() string
	assetVal() Value
	describe(passphrase string) string
}

// TransferEvent matches a CAP-67 "transfer" asset event emitted in a
// TransactionMetaV4 operation event stream.
//
// Zero/nil fields act as wildcards. From and To accept strkey addresses
// (G…, C…, M…, B…, L…), xdr.AccountId, xdr.MuxedAccount, or xdr.ScAddress.
// Asset accepts "native", "XLM", "CODE:ISSUER", or xdr.Asset (and pointers).
// Amount accepts signed/unsigned Go integers, xdr.Int64, big.Int, *big.Int,
// xdr.Int128Parts, or a base-10 integer string. ToMuxedID matches the optional
// "to_muxed_id" entry in the event data map (uint64, int64, int, []byte,
// string, or xdr.ScVal).
type TransferEvent struct {
	ContractID string
	From       Value
	To         Value
	Asset      Value
	Amount     Value
	ToMuxedID  Value
}

func (TransferEvent) isAssetEvent()        {}
func (TransferEvent) kind() string         { return "transfer" }
func (e TransferEvent) contractID() string { return e.ContractID }
func (e TransferEvent) assetVal() Value    { return e.Asset }

// MintEvent matches a CAP-67 "mint" asset event (V4 shape: topics
// ["mint", to, asset]).
type MintEvent struct {
	ContractID string
	To         Value
	Asset      Value
	Amount     Value
	ToMuxedID  Value
}

func (MintEvent) isAssetEvent()        {}
func (MintEvent) kind() string         { return "mint" }
func (e MintEvent) contractID() string { return e.ContractID }
func (e MintEvent) assetVal() Value    { return e.Asset }

// BurnEvent matches a CAP-67 "burn" asset event (V4 shape: topics
// ["burn", from, asset]).
type BurnEvent struct {
	ContractID string
	From       Value
	Asset      Value
	Amount     Value
}

func (BurnEvent) isAssetEvent()        {}
func (BurnEvent) kind() string         { return "burn" }
func (e BurnEvent) contractID() string { return e.ContractID }
func (e BurnEvent) assetVal() Value    { return e.Asset }

// ClawbackEvent matches a CAP-67 "clawback" asset event (V4 shape: topics
// ["clawback", from, asset]).
type ClawbackEvent struct {
	ContractID string
	From       Value
	Asset      Value
	Amount     Value
}

func (ClawbackEvent) isAssetEvent()        {}
func (ClawbackEvent) kind() string         { return "clawback" }
func (e ClawbackEvent) contractID() string { return e.ContractID }
func (e ClawbackEvent) assetVal() Value    { return e.Asset }

// parsedAssetEvent holds a decoded CAP-67 unified asset event.
type parsedAssetEvent struct {
	kind        string
	contractID  string
	from        string
	to          string
	asset       string
	amount      *big.Int
	hasMuxedID  bool
	muxedIDType xdr.ScValType
	muxedU64    uint64
	muxedBytes  []byte
	muxedStr    string
}

// AssertAssetTransfer checks that a Protocol 23 (TransactionMetaV4) meta
// contains at least one CAP-67 "transfer" operation event matching want.
//
// Pass WithNetworkPassphrase to additionally verify that the event's contract
// ID matches the offline-derived Stellar Asset Contract (SAC) ID for want.Asset.
func AssertAssetTransfer(t TB, meta Value, want TransferEvent, opts ...Option) bool {
	t.Helper()
	const assertion = "AssertAssetTransfer"
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	raw, ok := v4OperationEvents(t, name, meta)
	if !ok {
		return false
	}

	var parsed []parsedAssetEvent
	if !guard(t, name, func() {
		parsed = parseAssetEvents(raw)
	}) {
		return false
	}

	for _, ev := range parsed {
		matched, err := matchAssetEvent(ev, want, cfg.networkPassphrase)
		if err != nil {
			t.Errorf("%s: invalid matcher: %v", name, err)
			return false
		}
		if matched {
			return true
		}
	}

	t.Errorf("%s: no transfer event matched %s\n\n%s",
		name, want.describe(cfg.networkPassphrase), indent(describeParsedAssetEvents(parsed)))
	return false
}

// AssertAssetEvents checks that the CAP-67 asset events emitted across the
// operations of a Protocol 23 (TransactionMetaV4) meta match want in exact
// count and order.
//
// Non-asset contract events in the operation stream are ignored so custom
// contract logs do not interfere with checking value movement sequences such
// as path payments and DEX trades. Pass WithNetworkPassphrase to verify SAC
// contract IDs offline for events that specify an Asset.
func AssertAssetEvents(t TB, meta Value, want []AssetEvent, opts ...Option) bool {
	t.Helper()
	const assertion = "AssertAssetEvents"
	cfg := newConfig(opts...)
	name := cfg.assertionName(assertion)

	raw, ok := v4OperationEvents(t, name, meta)
	if !ok {
		return false
	}

	var parsed []parsedAssetEvent
	if !guard(t, name, func() {
		parsed = parseAssetEvents(raw)
	}) {
		return false
	}

	if len(parsed) != len(want) {
		t.Errorf("%s: meta has %d asset event(s), want %d\n\n%s",
			name, len(parsed), len(want), indent(describeParsedAssetEvents(parsed)))
		return false
	}

	for i, w := range want {
		if w == nil {
			t.Errorf("%s: want[%d] is nil", name, i)
			return false
		}
		matched, err := matchAssetEvent(parsed[i], w, cfg.networkPassphrase)
		if err != nil {
			t.Errorf("%s: want[%d]: invalid matcher: %v", name, i, err)
			return false
		}
		if matched {
			continue
		}
		t.Errorf("%s: asset event %d of %d does not match\n  actual:   %s\n  expected: %s\n\n%s",
			name, i, len(want),
			describeParsedAssetEvent(parsed[i]),
			w.describe(cfg.networkPassphrase),
			indent(describeParsedAssetEvents(parsed)))
		return false
	}
	return true
}

func parseAssetEvents(raw []xdr.ContractEvent) []parsedAssetEvent {
	out := make([]parsedAssetEvent, 0, len(raw))
	for _, ev := range raw {
		pe, ok := parseOneAssetEvent(ev)
		if !ok {
			continue
		}
		out = append(out, pe)
	}
	return out
}

func parseOneAssetEvent(ev xdr.ContractEvent) (parsedAssetEvent, bool) {
	if ev.Type != xdr.ContractEventTypeContract || ev.Body.V != 0 || ev.Body.V0 == nil {
		return parsedAssetEvent{}, false
	}
	topics := ev.Body.V0.Topics
	if len(topics) < 2 {
		return parsedAssetEvent{}, false
	}
	sym, ok := topics[0].GetSym()
	if !ok {
		return parsedAssetEvent{}, false
	}
	kind := string(sym)
	switch kind {
	case "transfer", "mint", "burn", "clawback":
	default:
		return parsedAssetEvent{}, false
	}

	pe := parsedAssetEvent{kind: kind}
	if ev.ContractId != nil {
		if cid, err := contractIDString(*ev.ContractId); err == nil {
			pe.contractID = cid
		}
	}

	switch kind {
	case "transfer":
		if len(topics) < 3 {
			return parsedAssetEvent{}, false
		}
		from, err := scAddressString(topics[1])
		if err != nil {
			return parsedAssetEvent{}, false
		}
		to, err := scAddressString(topics[2])
		if err != nil {
			return parsedAssetEvent{}, false
		}
		pe.from = from
		pe.to = to
		if len(topics) >= 4 {
			pe.asset = extractAssetString(topics[3])
		}
	case "mint":
		to, err := scAddressString(topics[1])
		if err != nil {
			return parsedAssetEvent{}, false
		}
		pe.to = to
		if len(topics) >= 3 {
			pe.asset = extractAssetString(topics[2])
		}
	case "burn", "clawback":
		from, err := scAddressString(topics[1])
		if err != nil {
			return parsedAssetEvent{}, false
		}
		pe.from = from
		if len(topics) >= 3 {
			pe.asset = extractAssetString(topics[2])
		}
	}

	amt, hasMuxed, mType, mU64, mBytes, mStr, ok := parseAssetEventData(ev.Body.V0.Data)
	if !ok {
		return parsedAssetEvent{}, false
	}
	pe.amount = amt
	pe.hasMuxedID = hasMuxed
	pe.muxedIDType = mType
	pe.muxedU64 = mU64
	pe.muxedBytes = mBytes
	pe.muxedStr = mStr
	return pe, true
}

func parseAssetEventData(data xdr.ScVal) (amt *big.Int, hasMuxed bool, mType xdr.ScValType, mU64 uint64, mBytes []byte, mStr string, ok bool) {
	if parts, isI128 := data.GetI128(); isI128 {
		return i128ToBigInt(parts), false, 0, 0, nil, "", true
	}
	m, isMap := data.GetMap()
	if !isMap || m == nil {
		return nil, false, 0, 0, nil, "", false
	}

	var foundAmount bool
	for _, entry := range *m {
		k, isSym := entry.Key.GetSym()
		if !isSym {
			continue
		}
		switch string(k) {
		case "amount":
			parts, isI128 := entry.Val.GetI128()
			if !isI128 {
				return nil, false, 0, 0, nil, "", false
			}
			amt = i128ToBigInt(parts)
			foundAmount = true
		case "to_muxed_id":
			switch entry.Val.Type {
			case xdr.ScValTypeScvU64:
				if v, valid := entry.Val.GetU64(); valid {
					hasMuxed = true
					mType = xdr.ScValTypeScvU64
					mU64 = uint64(v)
				}
			case xdr.ScValTypeScvBytes:
				if v, valid := entry.Val.GetBytes(); valid {
					hasMuxed = true
					mType = xdr.ScValTypeScvBytes
					mBytes = make([]byte, len(v))
					copy(mBytes, v)
				}
			case xdr.ScValTypeScvString:
				if v, valid := entry.Val.GetStr(); valid {
					hasMuxed = true
					mType = xdr.ScValTypeScvString
					mStr = string(v)
				}
			case xdr.ScValTypeScvVoid:
				// Pre-CAP-86 explicit absence of a muxed destination.
			default:
				return nil, false, 0, 0, nil, "", false
			}
		}
	}
	if !foundAmount {
		return nil, false, 0, 0, nil, "", false
	}
	return amt, hasMuxed, mType, mU64, mBytes, mStr, true
}

func matchAssetEvent(got parsedAssetEvent, want AssetEvent, passphrase string) (bool, error) {
	if got.kind != want.kind() {
		return false, nil
	}

	wantContractID := strings.TrimSpace(want.contractID())
	if wantContractID != "" && got.contractID != wantContractID {
		return false, nil
	}

	wantAsset := ""
	if want.assetVal() != nil && !isEmptyString(want.assetVal()) {
		spec, xdrAsset, hasXDR, err := resolveAssetForEvent(want.assetVal())
		if err != nil {
			return false, fmt.Errorf("asset: %w", err)
		}
		wantAsset = spec.id
		if passphrase != "" && hasXDR {
			sacID, err := assetContractID(xdrAsset, passphrase)
			if err != nil {
				return false, fmt.Errorf("deriving SAC contract ID for %s: %w", wantAsset, err)
			}
			if got.contractID != sacID {
				return false, nil
			}
		}
	}
	if wantAsset != "" && got.asset != wantAsset {
		return false, nil
	}

	switch w := want.(type) {
	case TransferEvent:
		if ok, err := matchOptionalAddress(got.from, w.From); err != nil {
			return false, fmt.Errorf("from: %w", err)
		} else if !ok {
			return false, nil
		}
		if ok, err := matchOptionalAddress(got.to, w.To); err != nil {
			return false, fmt.Errorf("to: %w", err)
		} else if !ok {
			return false, nil
		}
		if ok, err := matchOptionalAmount(got.amount, w.Amount); err != nil {
			return false, fmt.Errorf("amount: %w", err)
		} else if !ok {
			return false, nil
		}
		return matchOptionalMuxedID(got, w.ToMuxedID)
	case MintEvent:
		if ok, err := matchOptionalAddress(got.to, w.To); err != nil {
			return false, fmt.Errorf("to: %w", err)
		} else if !ok {
			return false, nil
		}
		if ok, err := matchOptionalAmount(got.amount, w.Amount); err != nil {
			return false, fmt.Errorf("amount: %w", err)
		} else if !ok {
			return false, nil
		}
		return matchOptionalMuxedID(got, w.ToMuxedID)
	case BurnEvent:
		if ok, err := matchOptionalAddress(got.from, w.From); err != nil {
			return false, fmt.Errorf("from: %w", err)
		} else if !ok {
			return false, nil
		}
		return matchOptionalAmount(got.amount, w.Amount)
	case ClawbackEvent:
		if ok, err := matchOptionalAddress(got.from, w.From); err != nil {
			return false, fmt.Errorf("from: %w", err)
		} else if !ok {
			return false, nil
		}
		return matchOptionalAmount(got.amount, w.Amount)
	default:
		return false, fmt.Errorf("unsupported asset event type %T", want)
	}
}

func isEmptyString(v Value) bool {
	s, ok := v.(string)
	return ok && strings.TrimSpace(s) == ""
}

func matchOptionalAddress(got string, want Value) (bool, error) {
	if want == nil || isEmptyString(want) {
		return true, nil
	}
	wantAddr, err := resolveEventAddress(want)
	if err != nil {
		return false, err
	}
	if got == wantAddr {
		return true, nil
	}
	// If the caller supplied a muxed M... address while the event topic stores
	// the underlying G... account (standard CAP-67 representation), compare the
	// underlying G... accounts.
	if vb, err := strkey.Version(wantAddr); err == nil && vb == strkey.VersionByteMuxedAccount {
		base, baseErr := addressFromString(wantAddr)
		if baseErr == nil && got == base {
			return true, nil
		}
	}
	return false, nil
}

func resolveEventAddress(v Value) (string, error) {
	switch val := v.(type) {
	case string:
		trimmed := strings.TrimSpace(val)
		if _, err := strkey.Version(trimmed); err != nil {
			return "", fmt.Errorf("%q is not a valid strkey address: %w", val, err)
		}
		return trimmed, nil
	case xdr.AccountId:
		aid := val
		return aid.GetAddress()
	case *xdr.AccountId:
		if val == nil {
			return "", fmt.Errorf("value is a nil *xdr.AccountId")
		}
		return val.GetAddress()
	case xdr.MuxedAccount:
		aid := val.ToAccountId()
		return aid.GetAddress()
	case *xdr.MuxedAccount:
		if val == nil {
			return "", fmt.Errorf("value is a nil *xdr.MuxedAccount")
		}
		aid := val.ToAccountId()
		return aid.GetAddress()
	case xdr.ScAddress:
		return val.String()
	case *xdr.ScAddress:
		if val == nil {
			return "", fmt.Errorf("value is a nil *xdr.ScAddress")
		}
		return val.String()
	default:
		return "", fmt.Errorf("unsupported address type %T", v)
	}
}

func scAddressString(v xdr.ScVal) (string, error) {
	addr, ok := v.GetAddress()
	if !ok {
		return "", fmt.Errorf("topic is %s, want ScAddress", v.Type)
	}
	return addr.String()
}

func extractAssetString(v xdr.ScVal) string {
	if s, ok := v.GetStr(); ok {
		return canonicalAssetString(string(s))
	}
	if s, ok := v.GetSym(); ok {
		return canonicalAssetString(string(s))
	}
	return ""
}

func canonicalAssetString(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.EqualFold(trimmed, "native") || strings.EqualFold(trimmed, "xlm") {
		return "native"
	}
	spec, err := assetSpecFromString(trimmed)
	if err == nil {
		return spec.id
	}
	return trimmed
}

func resolveAssetForEvent(v Value) (assetSpec, xdr.Asset, bool, error) {
	spec, err := assetSpecFrom(v)
	if err != nil {
		return assetSpec{}, xdr.Asset{}, false, err
	}
	if spec.native {
		return spec, xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}, true, nil
	}
	switch val := v.(type) {
	case xdr.Asset:
		return spec, val, true, nil
	case *xdr.Asset:
		return spec, *val, true, nil
	case xdr.TrustLineAsset:
		if val.Type == xdr.AssetTypeAssetTypeCreditAlphanum4 || val.Type == xdr.AssetTypeAssetTypeCreditAlphanum12 {
			return spec, val.ToAsset(), true, nil
		}
	case *xdr.TrustLineAsset:
		if val.Type == xdr.AssetTypeAssetTypeCreditAlphanum4 || val.Type == xdr.AssetTypeAssetTypeCreditAlphanum12 {
			return spec, val.ToAsset(), true, nil
		}
	case string:
		assets, err := xdr.BuildAssets(spec.id)
		if err == nil && len(assets) == 1 {
			return spec, assets[0], true, nil
		}
	}
	return spec, xdr.Asset{}, false, nil
}

func assetContractID(asset xdr.Asset, passphrase string) (string, error) {
	id, err := asset.ContractID(passphrase)
	if err != nil {
		return "", err
	}
	return strkey.Encode(strkey.VersionByteContract, id[:])
}

func matchOptionalAmount(got *big.Int, want Value) (bool, error) {
	if want == nil {
		return true, nil
	}
	w, err := amountToBigInt(want)
	if err != nil {
		return false, err
	}
	if got == nil {
		return false, nil
	}
	return got.Cmp(w) == 0, nil
}

func amountToBigInt(v Value) (*big.Int, error) {
	switch val := v.(type) {
	case int:
		return big.NewInt(int64(val)), nil
	case int32:
		return big.NewInt(int64(val)), nil
	case int64:
		return big.NewInt(val), nil
	case xdr.Int64:
		return big.NewInt(int64(val)), nil
	case uint:
		return new(big.Int).SetUint64(uint64(val)), nil
	case uint32:
		return new(big.Int).SetUint64(uint64(val)), nil
	case uint64:
		return new(big.Int).SetUint64(val), nil
	case big.Int:
		return new(big.Int).Set(&val), nil
	case *big.Int:
		if val == nil {
			return nil, fmt.Errorf("amount is a nil *big.Int")
		}
		return new(big.Int).Set(val), nil
	case xdr.Int128Parts:
		return i128ToBigInt(val), nil
	case *xdr.Int128Parts:
		if val == nil {
			return nil, fmt.Errorf("amount is a nil *xdr.Int128Parts")
		}
		return i128ToBigInt(*val), nil
	case string:
		n, ok := new(big.Int).SetString(strings.TrimSpace(val), 10)
		if !ok {
			return nil, fmt.Errorf("%q is not a valid base-10 integer amount", val)
		}
		return n, nil
	default:
		return nil, fmt.Errorf("unsupported amount type %T", v)
	}
}

func matchOptionalMuxedID(got parsedAssetEvent, want Value) (bool, error) {
	if want == nil {
		return true, nil
	}
	if !got.hasMuxedID {
		return false, nil
	}
	switch val := want.(type) {
	case uint64:
		return got.muxedIDType == xdr.ScValTypeScvU64 && got.muxedU64 == val, nil
	case *uint64:
		if val == nil {
			return true, nil
		}
		return got.muxedIDType == xdr.ScValTypeScvU64 && got.muxedU64 == *val, nil
	case int:
		if val < 0 {
			return false, fmt.Errorf("muxed ID %d must be non-negative", val)
		}
		return got.muxedIDType == xdr.ScValTypeScvU64 && got.muxedU64 == uint64(val), nil
	case int64:
		if val < 0 {
			return false, fmt.Errorf("muxed ID %d must be non-negative", val)
		}
		return got.muxedIDType == xdr.ScValTypeScvU64 && got.muxedU64 == uint64(val), nil
	case []byte:
		return got.muxedIDType == xdr.ScValTypeScvBytes && bytes.Equal(got.muxedBytes, val), nil
	case string:
		return got.muxedIDType == xdr.ScValTypeScvString && got.muxedStr == val, nil
	case xdr.ScVal:
		return matchMuxedScVal(got, val)
	case *xdr.ScVal:
		if val == nil {
			return true, nil
		}
		return matchMuxedScVal(got, *val)
	default:
		return false, fmt.Errorf("unsupported to_muxed_id type %T", want)
	}
}

func matchMuxedScVal(got parsedAssetEvent, want xdr.ScVal) (bool, error) {
	switch want.Type {
	case xdr.ScValTypeScvU64:
		u, ok := want.GetU64()
		return ok && got.muxedIDType == xdr.ScValTypeScvU64 && got.muxedU64 == uint64(u), nil
	case xdr.ScValTypeScvBytes:
		b, ok := want.GetBytes()
		return ok && got.muxedIDType == xdr.ScValTypeScvBytes && bytes.Equal(got.muxedBytes, b), nil
	case xdr.ScValTypeScvString:
		s, ok := want.GetStr()
		return ok && got.muxedIDType == xdr.ScValTypeScvString && got.muxedStr == string(s), nil
	default:
		return false, fmt.Errorf("unsupported ScVal type %s for to_muxed_id", want.Type)
	}
}

func i128ToBigInt(parts xdr.Int128Parts) *big.Int {
	v := new(big.Int).SetInt64(int64(parts.Hi))
	v.Lsh(v, 64)
	v.Add(v, new(big.Int).SetUint64(uint64(parts.Lo)))
	return v
}

// formatBigStroops formats a signed i128/big.Int stroops amount with both raw
// stroops and 7-decimal unit representation, preserving negative signs cleanly.
func formatBigStroops(v *big.Int, asset string) string {
	if v == nil {
		return "?"
	}
	unit := canonicalAssetUnit(asset)
	neg := v.Sign() < 0
	abs := new(big.Int).Abs(v)
	scale := big.NewInt(10_000_000)
	whole, frac := new(big.Int).QuoRem(abs, scale, new(big.Int))
	sign := ""
	if neg {
		sign = "-"
	}
	if unit != "" {
		return fmt.Sprintf("%s (%s%s.%07d %s)", v.String(), sign, whole.String(), frac.Int64(), unit)
	}
	return fmt.Sprintf("%s (%s%s.%07d)", v.String(), sign, whole.String(), frac.Int64())
}

func canonicalAssetUnit(canonical string) string {
	switch canonical {
	case "":
		return ""
	case "native":
		return "XLM"
	default:
		if code, issuer, ok := strings.Cut(canonical, ":"); ok {
			return code + ":" + shorten(issuer)
		}
		return canonical
	}
}

func describeParsedAssetEvents(events []parsedAssetEvent) string {
	if len(events) == 0 {
		return "the transaction meta carries no CAP-67 asset events"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "asset events present (%d):\n", len(events))
	for i, ev := range events {
		fmt.Fprintf(&b, "  [%d] %s\n", i, describeParsedAssetEvent(ev))
	}
	return strings.TrimRight(b.String(), "\n")
}

func describeParsedAssetEvent(ev parsedAssetEvent) string {
	var parts []string
	parts = append(parts, ev.kind)
	if ev.from != "" {
		parts = append(parts, "from="+shorten(ev.from))
	}
	if ev.to != "" {
		parts = append(parts, "to="+shorten(ev.to))
	}
	if ev.asset != "" {
		parts = append(parts, "asset="+formatCanonicalAsset(ev.asset))
	}
	parts = append(parts, "amount="+formatBigStroops(ev.amount, ev.asset))
	if ev.hasMuxedID {
		parts = append(parts, "to_muxed_id="+formatMuxedID(ev.muxedIDType, ev.muxedU64, ev.muxedBytes, ev.muxedStr))
	}
	if ev.contractID != "" {
		parts = append(parts, "contract="+shorten(ev.contractID))
	}
	return strings.Join(parts, " ")
}

func formatCanonicalAsset(asset string) string {
	if asset == "native" {
		return "native"
	}
	if code, issuer, ok := strings.Cut(asset, ":"); ok {
		return code + ":" + shorten(issuer)
	}
	return asset
}

func formatMuxedID(t xdr.ScValType, u uint64, b []byte, s string) string {
	switch t {
	case xdr.ScValTypeScvU64:
		return strconv.FormatUint(u, 10)
	case xdr.ScValTypeScvBytes:
		return "0x" + hex.EncodeToString(b)
	case xdr.ScValTypeScvString:
		return fmt.Sprintf("%q", s)
	default:
		return "?"
	}
}

func (e TransferEvent) describe(passphrase string) string {
	return describeWantedAssetEvent("transfer", e.ContractID, e.From, e.To, e.Asset, e.Amount, e.ToMuxedID, passphrase)
}

func (e MintEvent) describe(passphrase string) string {
	return describeWantedAssetEvent("mint", e.ContractID, nil, e.To, e.Asset, e.Amount, e.ToMuxedID, passphrase)
}

func (e BurnEvent) describe(passphrase string) string {
	return describeWantedAssetEvent("burn", e.ContractID, e.From, nil, e.Asset, e.Amount, nil, passphrase)
}

func (e ClawbackEvent) describe(passphrase string) string {
	return describeWantedAssetEvent("clawback", e.ContractID, e.From, nil, e.Asset, e.Amount, nil, passphrase)
}

func describeWantedAssetEvent(kind, contractID string, from, to, asset, amount, muxed Value, passphrase string) string {
	parts := []string{kind}
	if from != nil && !isEmptyString(from) {
		if addr, err := resolveEventAddress(from); err == nil {
			parts = append(parts, "from="+shorten(addr))
		} else {
			parts = append(parts, fmt.Sprintf("from=%v", from))
		}
	}
	if to != nil && !isEmptyString(to) {
		if addr, err := resolveEventAddress(to); err == nil {
			parts = append(parts, "to="+shorten(addr))
		} else {
			parts = append(parts, fmt.Sprintf("to=%v", to))
		}
	}
	canonicalAsset := ""
	if asset != nil && !isEmptyString(asset) {
		if spec, xdrAsset, hasXDR, err := resolveAssetForEvent(asset); err == nil {
			canonicalAsset = spec.id
			parts = append(parts, "asset="+formatCanonicalAsset(canonicalAsset))
			if passphrase != "" && hasXDR && strings.TrimSpace(contractID) == "" {
				if sacID, err := assetContractID(xdrAsset, passphrase); err == nil {
					contractID = sacID
				}
			}
		} else {
			parts = append(parts, fmt.Sprintf("asset=%v", asset))
		}
	}
	if amount != nil {
		if amt, err := amountToBigInt(amount); err == nil {
			parts = append(parts, "amount="+formatBigStroops(amt, canonicalAsset))
		} else {
			parts = append(parts, fmt.Sprintf("amount=%v", amount))
		}
	}
	if muxed != nil {
		switch v := muxed.(type) {
		case []byte:
			parts = append(parts, "to_muxed_id=0x"+hex.EncodeToString(v))
		case *uint64:
			if v != nil {
				parts = append(parts, fmt.Sprintf("to_muxed_id=%d", *v))
			}
		default:
			parts = append(parts, fmt.Sprintf("to_muxed_id=%v", v))
		}
	}
	if cid := strings.TrimSpace(contractID); cid != "" {
		parts = append(parts, "contract="+shorten(cid))
	}
	return strings.Join(parts, " ")
}
