// Package scvaljson reads the simplified JSON form of a Soroban value that
// `lens encode --scval` accepts, such as
//
//	{"vec": [{"symbol": "Balance"}, {"address": "GABC…"}]}
//
// The dialect belongs to stellar-xdr-lens, whose ParseScValJSON implements it,
// but no tagged lens release carries that function yet. This package covers the
// same forms until focus can require one, and should be replaced by the lens
// call then. Where lens is lenient — an out-of-range integer, an unknown tag
// read as a map — this is strict, because the values build ledger keys and a
// wrong key is indistinguishable from an entry that does not exist.
package scvaljson

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"regexp"
	"sort"
	"strings"

	"github.com/stellar/go-stellar-sdk/strkey"
	"github.com/stellar/go-stellar-sdk/xdr"
)

var symbolPattern = regexp.MustCompile(`^[a-zA-Z0-9_]{1,32}$`)

// IsSymbol reports whether s is a valid Soroban symbol.
func IsSymbol(s string) bool { return symbolPattern.MatchString(s) }

// Symbol returns s as a symbol value.
func Symbol(s string) (xdr.ScVal, error) {
	if !IsSymbol(s) {
		return xdr.ScVal{}, fmt.Errorf("%q is not a symbol: "+
			"a symbol is 1 to 32 letters, digits or underscores", s)
	}
	sym := xdr.ScSymbol(s)
	return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}, nil
}

// Parse reads one JSON document as a Soroban value.
//
// A single-key object names the type: void, bool, u32, i32, u64, i64,
// timepoint, duration, u128, i128, u256, i256, bytes (hex or base64), string,
// symbol, address, vec or map. A map is an object with symbol keys, or a list
// of {"key": …, "val": …} for any other key. Untagged, a string is an address
// when it is a G… or C… strkey, a symbol when it is a valid one and a string
// otherwise; a number is an i64, an array a vec and null a void.
func Parse(data []byte) (xdr.ScVal, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	// Integers wider than a float64's 53 bits are ordinary here.
	dec.UseNumber()

	var raw any
	if err := dec.Decode(&raw); err != nil {
		return xdr.ScVal{}, fmt.Errorf("reading the value as JSON: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return xdr.ScVal{}, errors.New("reading the value as JSON: unexpected data after the first value")
	}
	return value(raw)
}

func value(raw any) (xdr.ScVal, error) {
	switch v := raw.(type) {
	case nil:
		return xdr.ScVal{Type: xdr.ScValTypeScvVoid}, nil
	case bool:
		return xdr.NewScVal(xdr.ScValTypeScvBool, v)
	case json.Number:
		return tagged("i64", v)
	case string:
		if address, err := parseAddress(v); err == nil {
			return xdr.NewScVal(xdr.ScValTypeScvAddress, address)
		}
		if IsSymbol(v) {
			return Symbol(v)
		}
		return xdr.NewScVal(xdr.ScValTypeScvString, xdr.ScString(v))
	case []any:
		return vec(v)
	case map[string]any:
		if len(v) != 1 {
			return xdr.ScVal{}, fmt.Errorf("an object must have exactly one key naming its type, "+
				`such as {"symbol": "Balance"}; this one has %d (write a map as {"map": {…}})`, len(v))
		}
		for tag, payload := range v {
			return tagged(strings.ToLower(tag), payload)
		}
	}
	return xdr.ScVal{}, fmt.Errorf("unsupported JSON value %v", raw)
}

func tagged(tag string, payload any) (xdr.ScVal, error) {
	out, err := taggedValue(tag, payload)
	if err != nil {
		return xdr.ScVal{}, fmt.Errorf("%s: %w", tag, err)
	}
	return out, nil
}

func taggedValue(tag string, payload any) (xdr.ScVal, error) {
	switch tag {
	case "void":
		return xdr.ScVal{Type: xdr.ScValTypeScvVoid}, nil

	case "bool":
		b, ok := payload.(bool)
		if !ok {
			return xdr.ScVal{}, fmt.Errorf("want true or false, got %v", payload)
		}
		return xdr.NewScVal(xdr.ScValTypeScvBool, b)

	case "u32", "i32", "u64", "i64", "timepoint", "duration", "u128", "i128", "u256", "i256":
		return integer(tag, payload)

	case "vec":
		items, ok := payload.([]any)
		if !ok {
			return xdr.ScVal{}, fmt.Errorf("want an array, got %v", payload)
		}
		return vec(items)

	case "map":
		return scMap(payload)
	}

	text, ok := payload.(string)
	switch tag {
	case "symbol", "string", "address", "bytes":
		if !ok {
			return xdr.ScVal{}, fmt.Errorf("want a string, got %v", payload)
		}
	}
	switch tag {
	case "symbol":
		return Symbol(text)
	case "string":
		return xdr.NewScVal(xdr.ScValTypeScvString, xdr.ScString(text))
	case "address":
		address, err := parseAddress(text)
		if err != nil {
			return xdr.ScVal{}, err
		}
		return xdr.NewScVal(xdr.ScValTypeScvAddress, address)
	case "bytes":
		raw, err := hex.DecodeString(strings.TrimPrefix(text, "0x"))
		if err != nil {
			if raw, err = base64.StdEncoding.DecodeString(text); err != nil {
				return xdr.ScVal{}, fmt.Errorf("%q is neither hex nor base64", text)
			}
		}
		return xdr.NewScVal(xdr.ScValTypeScvBytes, xdr.ScBytes(raw))
	}
	return xdr.ScVal{}, errors.New("unknown value type; want void, bool, u32, i32, u64, i64, " +
		"timepoint, duration, u128, i128, u256, i256, bytes, string, symbol, address, vec or map")
}

func vec(items []any) (xdr.ScVal, error) {
	out := make(xdr.ScVec, 0, len(items))
	for i, item := range items {
		v, err := value(item)
		if err != nil {
			return xdr.ScVal{}, fmt.Errorf("element %d: %w", i, err)
		}
		out = append(out, v)
	}
	return xdr.NewScVal(xdr.ScValTypeScvVec, &out)
}

// scMap builds a map. The host keeps map entries sorted by key and rejects a
// map that is not, so an object's keys, which JSON leaves unordered, are
// sorted here. An entry list is taken in the order it is written.
func scMap(payload any) (xdr.ScVal, error) {
	var out xdr.ScMap
	switch v := payload.(type) {
	case map[string]any:
		names := make([]string, 0, len(v))
		for name := range v {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			key, err := Symbol(name)
			if err != nil {
				return xdr.ScVal{}, err
			}
			val, err := value(v[name])
			if err != nil {
				return xdr.ScVal{}, fmt.Errorf("entry %q: %w", name, err)
			}
			out = append(out, xdr.ScMapEntry{Key: key, Val: val})
		}
	case []any:
		for i, item := range v {
			entry, ok := item.(map[string]any)
			rawKey, hasKey := entry["key"]
			rawVal, hasVal := entry["val"]
			if !ok || !hasKey || !hasVal || len(entry) != 2 {
				return xdr.ScVal{}, fmt.Errorf(`entry %d: want {"key": …, "val": …}`, i)
			}
			key, err := value(rawKey)
			if err != nil {
				return xdr.ScVal{}, fmt.Errorf("entry %d key: %w", i, err)
			}
			val, err := value(rawVal)
			if err != nil {
				return xdr.ScVal{}, fmt.Errorf("entry %d val: %w", i, err)
			}
			out = append(out, xdr.ScMapEntry{Key: key, Val: val})
		}
	default:
		return xdr.ScVal{}, fmt.Errorf("want an object or a list of entries, got %v", payload)
	}
	return xdr.NewScVal(xdr.ScValTypeScvMap, &out)
}

// integer builds any of the integer arms. The payload may be a JSON number or
// a decimal string, since many JSON writers cannot emit a 128-bit number.
func integer(tag string, payload any) (xdr.ScVal, error) {
	var text string
	switch v := payload.(type) {
	case json.Number:
		text = v.String()
	case string:
		text = v
	default:
		return xdr.ScVal{}, fmt.Errorf("want an integer, got %v", payload)
	}
	n, ok := new(big.Int).SetString(text, 10)
	if !ok {
		return xdr.ScVal{}, fmt.Errorf("%q is not a decimal integer", text)
	}

	bits := map[string]uint{
		"u32": 32, "i32": 32, "u64": 64, "i64": 64, "timepoint": 64, "duration": 64,
		"u128": 128, "i128": 128, "u256": 256, "i256": 256,
	}[tag]
	low, high := new(big.Int), new(big.Int)
	if strings.HasPrefix(tag, "i") {
		high.Lsh(big.NewInt(1), bits-1)
		low.Neg(high)
	} else {
		high.Lsh(big.NewInt(1), bits)
	}
	if n.Cmp(low) < 0 || n.Cmp(high) >= 0 {
		return xdr.ScVal{}, fmt.Errorf("%s is out of range", n)
	}

	// word returns the i-th 64-bit word of the two's complement form, least
	// significant first. Rsh rounds toward negative infinity and And treats a
	// negative operand as sign-extended, so this is right for either sign.
	word := func(i uint) uint64 {
		w := new(big.Int).Rsh(n, 64*i)
		return w.And(w, new(big.Int).SetUint64(^uint64(0))).Uint64()
	}

	switch tag {
	case "u32":
		return xdr.NewScVal(xdr.ScValTypeScvU32, xdr.Uint32(n.Uint64()))
	case "i32":
		return xdr.NewScVal(xdr.ScValTypeScvI32, xdr.Int32(n.Int64()))
	case "u64":
		return xdr.NewScVal(xdr.ScValTypeScvU64, xdr.Uint64(n.Uint64()))
	case "i64":
		return xdr.NewScVal(xdr.ScValTypeScvI64, xdr.Int64(n.Int64()))
	case "timepoint":
		return xdr.NewScVal(xdr.ScValTypeScvTimepoint, xdr.TimePoint(n.Uint64()))
	case "duration":
		return xdr.NewScVal(xdr.ScValTypeScvDuration, xdr.Duration(n.Uint64()))
	case "u128":
		return xdr.NewScVal(xdr.ScValTypeScvU128,
			xdr.UInt128Parts{Hi: xdr.Uint64(word(1)), Lo: xdr.Uint64(word(0))})
	case "i128":
		return xdr.NewScVal(xdr.ScValTypeScvI128,
			xdr.Int128Parts{Hi: xdr.Int64(word(1)), Lo: xdr.Uint64(word(0))})
	case "u256":
		return xdr.NewScVal(xdr.ScValTypeScvU256, xdr.UInt256Parts{
			HiHi: xdr.Uint64(word(3)), HiLo: xdr.Uint64(word(2)),
			LoHi: xdr.Uint64(word(1)), LoLo: xdr.Uint64(word(0)),
		})
	default:
		return xdr.NewScVal(xdr.ScValTypeScvI256, xdr.Int256Parts{
			HiHi: xdr.Int64(word(3)), HiLo: xdr.Uint64(word(2)),
			LoHi: xdr.Uint64(word(1)), LoLo: xdr.Uint64(word(0)),
		})
	}
}

func parseAddress(s string) (xdr.ScAddress, error) {
	if raw, err := strkey.Decode(strkey.VersionByteContract, s); err == nil {
		var id xdr.ContractId
		copy(id[:], raw)
		return xdr.NewScAddress(xdr.ScAddressTypeScAddressTypeContract, id)
	}
	if account, err := xdr.AddressToAccountId(s); err == nil {
		return xdr.NewScAddress(xdr.ScAddressTypeScAddressTypeAccount, account)
	}
	return xdr.ScAddress{}, fmt.Errorf("%q is not a strkey account (G…) or contract (C…) address", s)
}
