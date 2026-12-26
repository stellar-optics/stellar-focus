package fuzz

// Structured generators for common XDR types.
//
// CorpusFor and friends hand out real, previously-captured XDR for mutation
// fuzzing, but a property test such as "any valid payment round-trips
// through golden" needs valid values to start from, not bytes to mutate. A
// Generator builds those: assets, accounts, operations, transactions and
// SCVals that are always well-formed, from a seed so a failing property can
// be reproduced.
//
//	g := fuzz.NewGenerator(seed)
//	tx := g.Transaction()
//	raw, err := tx.MarshalBinary() // always succeeds
//
// Deliberately built on math/rand/v2 rather than a third-party
// property-testing library, so importing this package for its generators
// never pulls in a dependency a non-test importer did not ask for.

import (
	"math/rand/v2"

	"github.com/stellar/go-stellar-sdk/xdr"
)

// Generator produces random, always-valid XDR values from a seed.
//
// A Generator is not safe for concurrent use; create one per goroutine.
type Generator struct {
	r *rand.Rand
}

// NewGenerator returns a Generator seeded for reproducible output: the same
// seed always produces the same sequence of values.
func NewGenerator(seed int64) *Generator {
	return &Generator{r: rand.New(rand.NewPCG(uint64(seed), uint64(seed)>>1|1))}
}

// Uint256 returns a random 32-byte value, the shape of an ed25519 public key
// or any other XDR uint256 field.
func (g *Generator) Uint256() xdr.Uint256 {
	var u xdr.Uint256
	for i := range u {
		u[i] = byte(g.r.UintN(256))
	}
	return u
}

// AccountID returns a random, syntactically valid ed25519 account ID. It is
// not a real funded account; it is valid XDR shaped like one.
func (g *Generator) AccountID() xdr.AccountId {
	u := g.Uint256()
	return xdr.AccountId{Type: xdr.PublicKeyTypePublicKeyTypeEd25519, Ed25519: &u}
}

// MuxedAccount returns a random ed25519 muxed account (never a muxed-ID
// variant, which is comparatively rare in practice and exercised separately
// by anything that specifically targets KEY_TYPE_MUXED_ED25519).
func (g *Generator) MuxedAccount() xdr.MuxedAccount {
	u := g.Uint256()
	return xdr.MuxedAccount{Type: xdr.CryptoKeyTypeKeyTypeEd25519, Ed25519: &u}
}

// assetCodeLetters are the characters a Stellar asset code may use.
const assetCodeLetters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789"

// assetCode returns a random code of the given length, used for both
// alphanum4 and alphanum12 asset codes.
func (g *Generator) assetCode(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = assetCodeLetters[g.r.IntN(len(assetCodeLetters))]
	}
	return string(b)
}

// Asset returns a random asset: roughly a third native, a third alphanum4,
// a third alphanum12, which is the mix a decoder actually has to handle.
func (g *Generator) Asset() xdr.Asset {
	switch g.r.IntN(3) {
	case 0:
		return xdr.Asset{Type: xdr.AssetTypeAssetTypeNative}
	case 1:
		var code xdr.AssetCode4
		copy(code[:], g.assetCode(len(code)))
		return xdr.Asset{
			Type: xdr.AssetTypeAssetTypeCreditAlphanum4,
			AlphaNum4: &xdr.AlphaNum4{
				AssetCode: code,
				Issuer:    g.AccountID(),
			},
		}
	default:
		var code xdr.AssetCode12
		copy(code[:], g.assetCode(len(code)))
		return xdr.Asset{
			Type: xdr.AssetTypeAssetTypeCreditAlphanum12,
			AlphaNum12: &xdr.AlphaNum12{
				AssetCode: code,
				Issuer:    g.AccountID(),
			},
		}
	}
}

// Int64 returns a random, non-negative int64, the range every amount and
// sequence-number field in practice uses.
func (g *Generator) Int64() int64 {
	return int64(g.r.Uint64() >> 1)
}

// PaymentOp returns a random payment operation.
func (g *Generator) PaymentOp() xdr.PaymentOp {
	return xdr.PaymentOp{
		Destination: g.MuxedAccount(),
		Asset:       g.Asset(),
		Amount:      xdr.Int64(g.Int64()),
	}
}

// Operation returns a random operation. Only PAYMENT is generated today;
// widen the switch here as more operation types get a generator.
func (g *Generator) Operation() xdr.Operation {
	paymentOp := g.PaymentOp()
	return xdr.Operation{
		Body: xdr.OperationBody{
			Type:      xdr.OperationTypePayment,
			PaymentOp: &paymentOp,
		},
	}
}

// Transaction returns a random transaction with between one and three
// payment operations, no memo, and no preconditions — the ordinary shape
// most transactions have.
func (g *Generator) Transaction() xdr.Transaction {
	ops := make([]xdr.Operation, 1+g.r.IntN(3))
	for i := range ops {
		ops[i] = g.Operation()
	}
	return xdr.Transaction{
		SourceAccount: g.MuxedAccount(),
		Fee:           xdr.Uint32(100 * uint32(len(ops))),
		SeqNum:        xdr.SequenceNumber(g.Int64()),
		Cond:          xdr.Preconditions{Type: xdr.PreconditionTypePrecondNone},
		Memo:          xdr.Memo{Type: xdr.MemoTypeMemoNone},
		Operations:    ops,
		Ext:           xdr.TransactionExt{V: 0},
	}
}

// scSymbolLetters are the characters an ScSymbol may use.
const scSymbolLetters = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789_"

// ScVal returns a random scalar SCVal: a bool, a 32/64-bit int, or a symbol.
// It deliberately stays off the recursive variants (vec, map): those need a
// depth limit of their own and are left for a future generator rather than
// risking an unbounded one here.
func (g *Generator) ScVal() xdr.ScVal {
	switch g.r.IntN(4) {
	case 0:
		b := g.r.IntN(2) == 1
		return xdr.ScVal{Type: xdr.ScValTypeScvBool, B: &b}
	case 1:
		u := xdr.Uint32(g.r.Uint32())
		return xdr.ScVal{Type: xdr.ScValTypeScvU32, U32: &u}
	case 2:
		i := xdr.Int64(g.Int64())
		return xdr.ScVal{Type: xdr.ScValTypeScvI64, I64: &i}
	default:
		n := 1 + g.r.IntN(30)
		b := make([]byte, n)
		for i := range b {
			b[i] = scSymbolLetters[g.r.IntN(len(scSymbolLetters))]
		}
		sym := xdr.ScSymbol(b)
		return xdr.ScVal{Type: xdr.ScValTypeScvSymbol, Sym: &sym}
	}
}
