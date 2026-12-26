package ledgerkey

import (
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// Offer returns the LedgerKey for an offer owned by address, as base64 XDR.
func Offer(address string, offerID uint64) (string, error) {
	accountID, err := xdr.AddressToAccountId(address)
	if err != nil {
		return "", fmt.Errorf("parse account address %q: %w", address, err)
	}

	var key xdr.LedgerKey
	if err := key.SetOffer(accountID, offerID); err != nil {
		return "", fmt.Errorf("build offer ledger key: %w", err)
	}
	return encode(key)
}

// Data returns the LedgerKey for a data entry owned by address under name, as
// base64 XDR.
//
// name must be at most 64 bytes, the protocol's limit for a data entry's name
// (XDR string64).
func Data(address string, name string) (string, error) {
	if len(name) > 64 {
		return "", fmt.Errorf("data entry name %q is %d bytes, longer than the 64-byte limit", name, len(name))
	}

	accountID, err := xdr.AddressToAccountId(address)
	if err != nil {
		return "", fmt.Errorf("parse account address %q: %w", address, err)
	}

	var key xdr.LedgerKey
	if err := key.SetData(accountID, name); err != nil {
		return "", fmt.Errorf("build data ledger key: %w", err)
	}
	return encode(key)
}

// ClaimableBalance returns the LedgerKey for a claimable balance, as base64
// XDR.
//
// balanceID accepts an xdr.ClaimableBalanceId, a "B…" strkey address, or 64
// hex characters naming the V0 balance id's 32-byte hash.
func ClaimableBalance(balanceID any) (string, error) {
	id, err := claimableBalanceID(balanceID)
	if err != nil {
		return "", err
	}

	var key xdr.LedgerKey
	if err := key.SetClaimableBalance(id); err != nil {
		return "", fmt.Errorf("build claimable balance ledger key: %w", err)
	}
	return encode(key)
}

// claimableBalanceID accepts the forms a caller may hold a claimable balance
// id in.
func claimableBalanceID(v any) (xdr.ClaimableBalanceId, error) {
	switch val := v.(type) {
	case xdr.ClaimableBalanceId:
		return val, nil
	case *xdr.ClaimableBalanceId:
		if val == nil {
			return xdr.ClaimableBalanceId{}, fmt.Errorf("balance id is a nil *xdr.ClaimableBalanceId")
		}
		return *val, nil
	case string:
		return claimableBalanceIDFromString(val)
	default:
		return xdr.ClaimableBalanceId{}, fmt.Errorf(
			"unsupported type %T; pass an xdr.ClaimableBalanceId, a \"B…\" strkey, or 64 hex characters", v)
	}
}

// claimableBalanceIDFromString accepts a claimable balance id as a "B…"
// strkey address or as 64 hex characters naming the V0 balance id's hash.
func claimableBalanceIDFromString(s string) (xdr.ClaimableBalanceId, error) {
	s = strings.TrimSpace(s)

	if strings.HasPrefix(s, "B") {
		var id xdr.ClaimableBalanceId
		if err := id.DecodeFromStrkey(s); err == nil {
			return id, nil
		}
	}

	raw, err := hex.DecodeString(strings.TrimPrefix(strings.ToLower(s), "0x"))
	if err != nil {
		return xdr.ClaimableBalanceId{}, fmt.Errorf("%q is neither a valid strkey nor hex: %w", s, err)
	}
	var hash xdr.Hash
	if len(raw) != len(hash) {
		return xdr.ClaimableBalanceId{}, fmt.Errorf(
			"%q is %d bytes of hex; a claimable balance V0 hash is %d bytes (%d characters)",
			s, len(raw), len(hash), 2*len(hash))
	}
	copy(hash[:], raw)
	return xdr.ClaimableBalanceId{
		Type: xdr.ClaimableBalanceIdTypeClaimableBalanceIdTypeV0,
		V0:   &hash,
	}, nil
}

// LiquidityPool returns the LedgerKey for a liquidity pool, as base64 XDR.
//
// poolID accepts an xdr.PoolId or 64 hex characters naming the pool's
// 32-byte id, with or without a "0x" prefix.
func LiquidityPool(poolID any) (string, error) {
	id, err := liquidityPoolID(poolID)
	if err != nil {
		return "", err
	}

	var key xdr.LedgerKey
	if err := key.SetLiquidityPool(id); err != nil {
		return "", fmt.Errorf("build liquidity pool ledger key: %w", err)
	}
	return encode(key)
}

// liquidityPoolID accepts the forms a caller may hold a pool id in.
func liquidityPoolID(v any) (xdr.PoolId, error) {
	switch val := v.(type) {
	case xdr.PoolId:
		return val, nil
	case *xdr.PoolId:
		if val == nil {
			return xdr.PoolId{}, fmt.Errorf("pool id is a nil *xdr.PoolId")
		}
		return *val, nil
	case string:
		return liquidityPoolIDFromHex(val)
	default:
		return xdr.PoolId{}, fmt.Errorf("unsupported type %T; pass an xdr.PoolId or 64 hex characters", v)
	}
}

// liquidityPoolIDFromHex accepts the pool id as hex, with or without a "0x"
// prefix.
func liquidityPoolIDFromHex(s string) (xdr.PoolId, error) {
	trimmed := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(s)), "0x")

	raw, err := hex.DecodeString(trimmed)
	if err != nil {
		return xdr.PoolId{}, fmt.Errorf("%q is not hex: %w", s, err)
	}
	var id xdr.PoolId
	if len(raw) != len(id) {
		return xdr.PoolId{}, fmt.Errorf(
			"%q is %d bytes of hex; a liquidity pool id is %d bytes (%d characters)",
			s, len(raw), len(id), 2*len(id))
	}
	copy(id[:], raw)
	return id, nil
}
